package client

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"
)

// Sigma's /v2/auth/token expects credentials in the JSON body, not in the
// standard OAuth2 form-encoded body. We construct a minimal token source that
// posts {"grant_type":"client_credentials","client_id":..,"client_secret":..}
// and parses Sigma's response shape.
//
// We use clientcredentials.Config wrapped in oauth2.ReuseTokenSource so the
// token is shared across all parallel resources for the lifetime of the
// provider. The standard library handles refresh-on-expiry automatically.

// newTokenSource returns an oauth2.TokenSource that fetches client-credentials
// tokens from Sigma and caches them via ReuseTokenSource.
func newTokenSource(ctx context.Context, baseURL, clientID, clientSecret string) oauth2.TokenSource {
	cfg := &clientcredentials.Config{
		ClientID:     clientID,
		ClientSecret: clientSecret,
		TokenURL:     baseURL + "/v2/auth/token",
		AuthStyle:    oauth2.AuthStyleInParams,
	}
	// ReuseTokenSource caches the token until shortly before expiry, then refreshes.
	return oauth2.ReuseTokenSource(nil, cfg.TokenSource(ctx))
}

const (
	tokenExchangeGrant    = "urn:ietf:params:oauth:grant-type:token-exchange"
	jwtTokenType          = "urn:ietf:params:oauth:token-type:jwt"
	accessTokenTokenType  = "urn:ietf:params:oauth:token-type:access_token"
	defaultTenantTokenTTL = 55 * time.Minute
)

// tenantTokenSource exchanges the parent's token for a tenant-admin token.
type tenantTokenSource struct {
	ctx                    context.Context
	tokenURL               string
	clientID, clientSecret string
	tenantID               string
	parent                 oauth2.TokenSource
}

// newTenantTokenSource returns a cached source of tokens that act as tenantID's admin.
func newTenantTokenSource(ctx context.Context, tokenURL, clientID, clientSecret, tenantID string, parent oauth2.TokenSource) oauth2.TokenSource {
	return oauth2.ReuseTokenSource(nil, &tenantTokenSource{
		ctx: ctx, tokenURL: tokenURL, clientID: clientID, clientSecret: clientSecret, tenantID: tenantID, parent: parent,
	})
}

func (s *tenantTokenSource) Token() (*oauth2.Token, error) {
	actor, err := s.parent.Token()
	if err != nil {
		return nil, err
	}
	subject, err := signHS256(s.clientID, s.clientSecret, map[string]any{
		"tenant": s.tenantID,
		"iat":    time.Now().Unix(),
		"exp":    time.Now().Add(5 * time.Minute).Unix(),
	})
	if err != nil {
		return nil, err
	}
	form := url.Values{
		"grant_type":         {tokenExchangeGrant},
		"subject_token":      {subject},
		"subject_token_type": {jwtTokenType},
		"actor_token":        {actor.AccessToken},
		"actor_token_type":   {accessTokenTokenType},
	}
	req, err := http.NewRequestWithContext(s.ctx, http.MethodPost, s.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Authorization", "Bearer "+actor.AccessToken)

	hc := http.DefaultClient
	if c, ok := s.ctx.Value(oauth2.HTTPClient).(*http.Client); ok && c != nil {
		hc = c
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("sigma: tenant token exchange: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != http.StatusTooManyRequests {
		return nil, fmt.Errorf("%w: tenant token exchange for tenant %s failed: HTTP %d: %s (check that tenant_id is a tenant of this organization and that the credentials belong to an Admin)", errTokenRejected, s.tenantID, resp.StatusCode, maskBody(body))
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("sigma: tenant token exchange for tenant %s failed: HTTP %d: %s", s.tenantID, resp.StatusCode, maskBody(body))
	}
	var out struct {
		AccessToken string  `json:"access_token"`
		TokenType   string  `json:"token_type"`
		ExpiresIn   float64 `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.AccessToken == "" {
		return nil, fmt.Errorf("sigma: tenant token exchange for tenant %s returned no access_token", s.tenantID)
	}
	ttl := defaultTenantTokenTTL
	if out.ExpiresIn > 0 {
		ttl = time.Duration(out.ExpiresIn) * time.Second
	}
	return &oauth2.Token{AccessToken: out.AccessToken, TokenType: "Bearer", Expiry: time.Now().Add(ttl)}, nil
}

// signHS256 builds a compact HS256 JWT with kid in the header.
func signHS256(kid, secret string, claims map[string]any) (string, error) {
	h, err := json.Marshal(map[string]string{"alg": "HS256", "kid": kid, "typ": "JWT"})
	if err != nil {
		return "", err
	}
	p, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	signing := enc.EncodeToString(h) + "." + enc.EncodeToString(p)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(signing))
	return signing + "." + enc.EncodeToString(mac.Sum(nil)), nil
}

// authTransport injects the Authorization header on every request, fetching a
// token from the wrapped TokenSource if needed. It is the *innermost*
// transport — wrapped by the retryablehttp transport so that retries reuse the
// same token.
type authTransport struct {
	src          oauth2.TokenSource
	base         http.RoundTripper
	scheme, host string // API origin; the token is only sent there
}

func (t *authTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != t.scheme || req.URL.Host != t.host {
		return nil, fmt.Errorf("%w: refusing to send credentials to %s://%s", errOffOrigin, req.URL.Scheme, req.URL.Host)
	}
	tok, err := t.src.Token()
	if err != nil {
		return nil, fmt.Errorf("sigma: fetching access token: %w", err)
	}
	// Clone the request so we don't mutate the caller's headers.
	req2 := req.Clone(req.Context())
	req2.Header.Set("Authorization", "Bearer "+tok.AccessToken)
	return t.base.RoundTrip(req2)
}
