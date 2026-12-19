package client

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/hashicorp/go-retryablehttp"
)

// errOffOrigin marks a request refused because it left the API origin; retrying can't help.
var errOffOrigin = errors.New("sigma: off-origin request")

// errTokenRejected marks a 4xx from a token exchange; retrying can't help.
var errTokenRejected = errors.New("sigma: token request rejected")

// maxRetryAfter is the longest Retry-After we'll wait out by retrying.
const maxRetryAfter = time.Minute

// Retry budgets: 429s are retried patiently; 5xx and network errors give up sooner.
const (
	maxRetries          = 10
	maxTransientRetries = 4
	retryWaitMin        = 1 * time.Second
	retryWaitMax        = 30 * time.Second
	cooldownMax         = 30 * time.Second
	cooldownFactor      = 500 * time.Millisecond
)

type retryStateKey struct{}

type retryState struct {
	method            string
	transientAttempts int
}

// withRetryState keeps the method available when a transport error has no
// response, alongside the request's own 5xx/network-error retry counter.
func withRetryState(ctx context.Context, method string) context.Context {
	return context.WithValue(ctx, retryStateKey{}, &retryState{method: method})
}

// out of 5xx/network-error budget for this request?
func spentTransient(ctx context.Context) bool {
	state, ok := ctx.Value(retryStateKey{}).(*retryState)
	if !ok {
		return false
	}
	state.transientAttempts++
	return state.transientAttempts > maxTransientRetries
}

// retryAfter parses Retry-After (seconds or HTTP-date).
func retryAfter(resp *http.Response) (time.Duration, bool) {
	ra := resp.Header.Get("Retry-After")
	if ra == "" {
		return 0, false
	}
	if secs, err := strconv.Atoi(ra); err == nil {
		return time.Duration(secs) * time.Second, true
	}
	if t, err := http.ParseTime(ra); err == nil {
		return time.Until(t), true
	}
	return 0, false
}

// retryPolicy retries 429 and 5xx with exponential backoff.
// Honors the Retry-After header when present (seconds or HTTP-date).
func retryPolicy(ctx context.Context, resp *http.Response, err error) (bool, error) {
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if errors.Is(err, errOffOrigin) || errors.Is(err, errTokenRejected) {
		return false, err
	}
	// Network error: default heuristic, bounded by the transient budget.
	if err != nil {
		retry, perr := retryablehttp.DefaultRetryPolicy(ctx, resp, err)
		if !retry {
			return false, perr
		}
		if state, ok := ctx.Value(retryStateKey{}).(*retryState); ok && state.method == http.MethodPost {
			// GOAWAY, EOF, and connection resets can arrive after a create
			// committed. net/http already handles safe HTTP/2 stream retries;
			// don't replay an ambiguous POST in this outer retry loop. A dial
			// failure is safe because no connection was established.
			var opErr *net.OpError
			if !errors.As(err, &opErr) || opErr.Op != "dial" {
				return false, fmt.Errorf("request may have completed; check Sigma for the object and use terraform import if it was created before retrying; not retrying POST after transport error: %w", err)
			}
		}
		return !spentTransient(ctx), perr
	}
	if resp == nil {
		return false, nil
	}
	// A long Retry-After (e.g. 3600s) won't clear within our retry budget; fail fast.
	if resp.StatusCode == http.StatusTooManyRequests {
		if wait, ok := retryAfter(resp); ok && wait > maxRetryAfter {
			return false, nil
		}
	}
	switch resp.StatusCode {
	case http.StatusTooManyRequests:
		return true, nil
	case http.StatusBadGateway, http.StatusServiceUnavailable:
		return !spentTransient(ctx), nil
	case http.StatusGatewayTimeout, http.StatusInternalServerError:
		// The request may have completed upstream; don't repeat a create.
		return !isPost(resp) && !spentTransient(ctx), nil
	}
	return false, nil
}

func isPost(resp *http.Response) bool {
	return resp.Request != nil && resp.Request.Method == http.MethodPost
}

// retryBackoff honors a positive Retry-After; otherwise jittered exponential.
// Sigma sends Retry-After: 0 on 429, which must not pin every retry to min.
func retryBackoff(min, max time.Duration, attempt int, resp *http.Response) time.Duration {
	if resp != nil {
		if wait, ok := retryAfter(resp); ok && wait > 0 {
			// Up to maxRetryAfter, matching what retryPolicy accepts.
			return clamp(wait, min, maxRetryAfter)
		}
	}
	return jittered(min, max, attempt)
}

// jittered is "equal jitter" exponential: half fixed, half random.
func jittered(min, max time.Duration, attempt int) time.Duration {
	base := min
	for i := 0; i < attempt && base < max; i++ {
		base *= 2
	}
	base = clamp(base, min, max)
	half := base / 2
	return half + rand.N(half+1)
}

func clamp(d, min, max time.Duration) time.Duration {
	if d > max {
		return max
	}
	if d < min {
		return min
	}
	return d
}

// throttle is a client-wide cooldown: after a 429 every request waits, so
// parallel workers back off together instead of re-tripping the limit.
type throttle struct {
	mu      sync.Mutex
	until   time.Time
	strikes int
}

func (t *throttle) wait(ctx context.Context) error {
	t.mu.Lock()
	d := time.Until(t.until)
	t.mu.Unlock()
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (t *throttle) observe(status int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	// Responses inside a cooldown belong to the burst that started it.
	if time.Now().Before(t.until) {
		return
	}
	if status != http.StatusTooManyRequests {
		if status < 400 {
			t.strikes = 0
		}
		return
	}
	t.strikes++
	d := clamp(cooldownFactor<<min(t.strikes-1, 6), cooldownFactor, cooldownMax)
	d = d/2 + rand.N(d/2+1)
	if until := time.Now().Add(d); until.After(t.until) {
		t.until = until
	}
}

// throttleTransport applies the shared cooldown to every attempt.
type throttleTransport struct {
	t    *throttle
	base http.RoundTripper
}

func (tt *throttleTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := tt.t.wait(req.Context()); err != nil {
		return nil, err
	}
	resp, err := tt.base.RoundTrip(req)
	if err == nil {
		tt.t.observe(resp.StatusCode)
	}
	return resp, err
}

// applyRetryPolicy wires the provider's retry, backoff and error handling onto rc.
func applyRetryPolicy(rc *retryablehttp.Client) {
	rc.CheckRetry = retryPolicy
	rc.Backoff = retryBackoff
	rc.ErrorHandler = surfaceLastResponse
}

// surfaceLastResponse returns the final response once retries run out, so Do can
// parse Sigma's error body instead of reporting a bare "giving up after N attempts".
func surfaceLastResponse(resp *http.Response, err error, _ int) (*http.Response, error) {
	if resp != nil && err == nil {
		return resp, nil
	}
	if resp != nil {
		_ = resp.Body.Close()
	}
	return nil, err
}
