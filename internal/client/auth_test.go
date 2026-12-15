package client

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

const (
	testClientID = "parent-client"
	testSecret   = "parent-secret"
	testTenantID = "tenant-org-1"
	actorToken   = "actor-tok"
	tenantToken  = "tenant-tok"
)

// verifySubjectJWT checks the subject token's kid, tenant claim and HS256 signature.
func verifySubjectJWT(t *testing.T, tok string) {
	t.Helper()
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		t.Fatalf("subject_token not a JWT: %q", tok)
	}
	enc := base64.RawURLEncoding
	mac := hmac.New(sha256.New, []byte(testSecret))
	mac.Write([]byte(parts[0] + "." + parts[1]))
	if got := parts[2]; got != enc.EncodeToString(mac.Sum(nil)) {
		t.Errorf("subject_token signature does not verify with the client secret")
	}
	var hdr map[string]string
	hb, _ := enc.DecodeString(parts[0])
	_ = json.Unmarshal(hb, &hdr)
	if hdr["alg"] != "HS256" || hdr["kid"] != testClientID {
		t.Errorf("header = %v, want alg HS256 and kid %s", hdr, testClientID)
	}
	var claims map[string]any
	cb, _ := enc.DecodeString(parts[1])
	_ = json.Unmarshal(cb, &claims)
	if claims["tenant"] != testTenantID {
		t.Errorf("tenant claim = %v, want %s", claims["tenant"], testTenantID)
	}
	if _, ok := claims["sub"]; ok {
		t.Errorf("sub claim set; tenant-admin impersonation must omit it")
	}
}

// tokenHandler serves client-credentials and token-exchange grants.
func tokenHandler(t *testing.T, exchanges *int32, exchangeStatus int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.PostForm.Get("grant_type") {
		case "client_credentials":
			_, _ = w.Write([]byte(`{"access_token":"` + actorToken + `","token_type":"bearer","expires_in":3600}`))
		case tokenExchangeGrant:
			atomic.AddInt32(exchanges, 1)
			if got := r.Header.Get("Authorization"); got != "Bearer "+actorToken {
				t.Errorf("exchange Authorization = %q, want actor bearer", got)
			}
			f := r.PostForm
			if f.Get("actor_token") != actorToken || f.Get("actor_token_type") != accessTokenTokenType || f.Get("subject_token_type") != jwtTokenType {
				t.Errorf("unexpected exchange form: %v", f)
			}
			verifySubjectJWT(t, f.Get("subject_token"))
			if exchangeStatus != http.StatusOK {
				w.WriteHeader(exchangeStatus)
				_, _ = w.Write([]byte(`{"message":"nope","access_token":"leaky"}`))
				return
			}
			_, _ = w.Write([]byte(`{"access_token":"` + tenantToken + `","token_type":"bearer","expires_in":3600}`))
		default:
			t.Errorf("unexpected grant_type %q", r.PostForm.Get("grant_type"))
			w.WriteHeader(http.StatusBadRequest)
		}
	}
}

func TestTenantImpersonation_UsesExchangedToken(t *testing.T) {
	var exchanges int32
	mux := http.NewServeMux()
	mux.HandleFunc("/v2/auth/token", tokenHandler(t, &exchanges, http.StatusOK))
	mux.HandleFunc("/v2/whoami", func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer "+tenantToken {
			t.Errorf("API Authorization = %q, want tenant token", got)
		}
		_, _ = w.Write([]byte(`{"organizationId":"` + testTenantID + `"}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c, err := New(context.Background(), Config{BaseURL: srv.URL, ClientID: testClientID, ClientSecret: testSecret, TenantID: testTenantID})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		var out map[string]string
		if err := c.Do(context.Background(), "GET", "/v2/whoami", nil, &out); err != nil {
			t.Fatal(err)
		}
		if out["organizationId"] != testTenantID {
			t.Fatalf("organizationId = %q", out["organizationId"])
		}
	}
	if n := atomic.LoadInt32(&exchanges); n != 1 {
		t.Errorf("token exchanges = %d, want 1 (token should be reused)", n)
	}
}

func TestTenantImpersonation_ExchangeFailure(t *testing.T) {
	var exchanges int32
	mux := http.NewServeMux()
	mux.HandleFunc("/v2/auth/token", tokenHandler(t, &exchanges, http.StatusForbidden))
	mux.HandleFunc("/v2/whoami", func(w http.ResponseWriter, r *http.Request) {
		t.Error("API called despite failed exchange")
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c, err := New(context.Background(), Config{BaseURL: srv.URL, ClientID: testClientID, ClientSecret: testSecret, TenantID: testTenantID})
	if err != nil {
		t.Fatal(err)
	}
	err = c.Do(context.Background(), "GET", "/v2/whoami", nil, nil)
	if err == nil {
		t.Fatal("expected error from failed exchange")
	}
	msg := err.Error()
	if !strings.Contains(msg, "403") || !strings.Contains(msg, testTenantID) {
		t.Errorf("error should name status and tenant: %s", msg)
	}
	for _, leak := range []string{"leaky", actorToken, testSecret} {
		if strings.Contains(msg, leak) {
			t.Errorf("error leaks %q: %s", leak, msg)
		}
	}
}

func TestTenantImpersonation_TenantBaseURL(t *testing.T) {
	var exchanges, parentAPICalls int32
	parentMux := http.NewServeMux()
	parentMux.HandleFunc("/v2/auth/token", tokenHandler(t, &exchanges, http.StatusOK))
	parentMux.HandleFunc("/v2/whoami", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&parentAPICalls, 1)
	})
	parent := httptest.NewServer(parentMux)
	defer parent.Close()

	tenant := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/auth/token" {
			t.Error("token requested from tenant region; must use parent base_url")
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+tenantToken {
			t.Errorf("tenant API Authorization = %q", got)
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer tenant.Close()

	c, err := New(context.Background(), Config{
		BaseURL: parent.URL, ClientID: testClientID, ClientSecret: testSecret,
		TenantID: testTenantID, TenantBaseURL: tenant.URL + "/",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Do(context.Background(), "GET", "/v2/whoami", nil, nil); err != nil {
		t.Fatal(err)
	}
	if c.BaseURL() != tenant.URL {
		t.Errorf("BaseURL() = %q, want tenant URL", c.BaseURL())
	}
	if atomic.LoadInt32(&parentAPICalls) != 0 {
		t.Error("API call went to parent region")
	}
}

func TestTenantBaseURL_Validation(t *testing.T) {
	cases := map[string]Config{
		"requires tenant_id": {TenantBaseURL: "https://aws-api.sigmacomputing.com"},
		"requires https":     {TenantID: testTenantID, TenantBaseURL: "http://aws-api.sigmacomputing.com"},
		"invalid":            {TenantID: testTenantID, TenantBaseURL: "::nope"},
	}
	for name, cfg := range cases {
		t.Run(name, func(t *testing.T) {
			cfg.ClientID, cfg.ClientSecret = testClientID, testSecret
			if _, err := New(context.Background(), cfg); err == nil {
				t.Error("expected error")
			}
		})
	}
}
