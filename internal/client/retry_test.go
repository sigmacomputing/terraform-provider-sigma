package client

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRetryPolicy_Retries429And5xx(t *testing.T) {
	cases := []struct {
		status int
		want   bool
	}{
		{http.StatusTooManyRequests, true},
		{http.StatusBadGateway, true},
		{http.StatusServiceUnavailable, true},
		{http.StatusGatewayTimeout, true},
		{http.StatusInternalServerError, true},
		{http.StatusOK, false},
		{http.StatusBadRequest, false},
		{http.StatusNotFound, false},
	}
	for _, tc := range []struct {
		status int
		want   bool
	}{
		{http.StatusTooManyRequests, true},
		{http.StatusServiceUnavailable, true},
		{http.StatusInternalServerError, false},
		{http.StatusGatewayTimeout, false},
	} {
		resp := &http.Response{StatusCode: tc.status, Request: &http.Request{Method: http.MethodPost}}
		if got, _ := retryPolicy(context.Background(), resp, nil); got != tc.want {
			t.Errorf("POST status=%d: retry=%v, want %v", tc.status, got, tc.want)
		}
	}
	for _, tc := range cases {
		resp := &http.Response{StatusCode: tc.status}
		got, _ := retryPolicy(context.Background(), resp, nil)
		if got != tc.want {
			t.Errorf("status=%d: retry=%v, want %v", tc.status, got, tc.want)
		}
	}
}

func TestRetryBackoff_HonorsRetryAfterSeconds(t *testing.T) {
	resp := &http.Response{
		StatusCode: http.StatusTooManyRequests,
		Header:     http.Header{"Retry-After": []string{"7"}},
	}
	got := retryBackoff(1*time.Second, 30*time.Second, 1, resp)
	want := 7 * time.Second
	if got != want {
		t.Errorf("Retry-After=7s: got %v, want %v", got, want)
	}
}

func TestRetryBackoff_ClampsRetryAfterToMax(t *testing.T) {
	resp := &http.Response{
		StatusCode: http.StatusTooManyRequests,
		Header:     http.Header{"Retry-After": []string{"3600"}},
	}
	got := retryBackoff(1*time.Second, 30*time.Second, 1, resp)
	if got != maxRetryAfter {
		t.Errorf("Retry-After=1h: got %v, want %v (clamped)", got, maxRetryAfter)
	}
}

// TestDo_SurfacesErrorBodyAfterRetries: a persistent 503 must come back as the
// API's error message, not "giving up after N attempts".
func TestDo_SurfacesErrorBodyAfterRetries(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"requestId":"r1","message":"SMTP Error: Invalid host or port","code":"service_error"}`))
	}))
	defer srv.Close()

	c := newTestClientNoAuth(srv.URL)
	c.http.RetryMax = 1
	applyRetryPolicy(c.http)
	err := c.Do(context.Background(), "PATCH", "/x", map[string]string{"a": "b"}, nil)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusServiceUnavailable || !strings.Contains(apiErr.Message, "Invalid host") {
		t.Fatalf("want 503 APIError with message, got %v", err)
	}
}

// TestDo_FailsFastOnLongRetryAfter: a 429 asking for a long wait is not retried
// and the wait is shown to the user.
func TestDo_FailsFastOnLongRetryAfter(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.Header().Set("Retry-After", "3600")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	c := newTestClientNoAuth(srv.URL)
	c.http.RetryMax = 4
	applyRetryPolicy(c.http)
	err := c.Do(context.Background(), "GET", "/x", nil, nil)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusTooManyRequests || !strings.Contains(apiErr.Message, "3600") {
		t.Fatalf("want 429 APIError mentioning 3600, got %v", err)
	}
	if calls != 1 {
		t.Errorf("expected 1 call (no retry), got %d", calls)
	}
}

// Sigma answers 429 with Retry-After: 0; that must not pin retries to the minimum.
func TestRetryBackoff_ZeroRetryAfterBacksOffExponentially(t *testing.T) {
	resp := &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{"Retry-After": []string{"0"}}}
	for attempt, wantMin := range []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second} {
		got := retryBackoff(time.Second, 30*time.Second, attempt, resp)
		if got < wantMin || got > 2*wantMin {
			t.Errorf("attempt %d: got %v, want in [%v, %v]", attempt, got, wantMin, 2*wantMin)
		}
	}
	if got := retryBackoff(time.Second, 30*time.Second, 20, resp); got > 30*time.Second || got < 15*time.Second {
		t.Errorf("capped attempt: got %v", got)
	}
}

func TestRetryPolicy_5xxBudgetIsPerRequest(t *testing.T) {
	ctx := withRetryState(context.Background(), http.MethodGet)
	resp := &http.Response{StatusCode: http.StatusServiceUnavailable}
	for i := 0; i < maxTransientRetries; i++ {
		if ok, _ := retryPolicy(ctx, resp, nil); !ok {
			t.Fatalf("retry %d refused", i)
		}
	}
	if ok, _ := retryPolicy(ctx, resp, nil); ok {
		t.Fatal("5xx retried past budget")
	}
	// 429 is not bound by the 5xx budget.
	if ok, _ := retryPolicy(ctx, &http.Response{StatusCode: http.StatusTooManyRequests}, nil); !ok {
		t.Fatal("429 refused after 5xx budget spent")
	}
}

// TestDo_Rides429Burst: a run of 429s longer than the old 4-retry budget succeeds.
func TestDo_Rides429Burst(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		if calls <= 7 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	c := newTestClientNoAuth(srv.URL)
	c.http.RetryMax = maxRetries
	applyRetryPolicy(c.http)
	if err := c.Do(context.Background(), "POST", "/x", map[string]string{"a": "b"}, nil); err != nil {
		t.Fatalf("want success after 429 burst, got %v", err)
	}
	if calls != 8 {
		t.Errorf("calls = %d, want 8", calls)
	}
}

// TestThrottle_429PausesOtherRequests: one 429 delays every request on the client.
func TestThrottle_429PausesOtherRequests(t *testing.T) {
	th := &throttle{}
	th.observe(http.StatusTooManyRequests)
	start := time.Now()
	if err := th.wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d < cooldownFactor/2-10*time.Millisecond {
		t.Errorf("waited %v, want >= %v", d, cooldownFactor/2)
	}
	th.observe(http.StatusOK)
	if th.strikes != 0 {
		t.Errorf("strikes not reset on success")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	th.observe(http.StatusTooManyRequests)
	if err := th.wait(ctx); err == nil {
		t.Error("wait ignored cancelled ctx")
	}
}

// TestThrottle_BurstCountsOnce: parallel 429s from one burst add a single strike.
func TestThrottle_BurstCountsOnce(t *testing.T) {
	th := &throttle{}
	for i := 0; i < 10; i++ {
		th.observe(http.StatusTooManyRequests)
	}
	if th.strikes != 1 {
		t.Errorf("strikes = %d, want 1", th.strikes)
	}
	if d := time.Until(th.until); d > cooldownFactor {
		t.Errorf("pause %v, want <= %v", d, cooldownFactor)
	}
	// A success landing mid-cooldown doesn't reset the burst.
	th.observe(http.StatusOK)
	if th.strikes != 1 {
		t.Errorf("strikes reset mid-cooldown")
	}
}

func TestRetryBackoff_HonorsRetryAfterUpToMinute(t *testing.T) {
	resp := &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{"Retry-After": []string{"45"}}}
	if got := retryBackoff(retryWaitMin, retryWaitMax, 0, resp); got != 45*time.Second {
		t.Errorf("got %v, want 45s", got)
	}
}

func TestRetryPolicy_NetworkErrorBudget(t *testing.T) {
	ctx := withRetryState(context.Background(), http.MethodGet)
	netErr := errors.New("dial tcp: connection refused")
	for i := 0; i < maxTransientRetries; i++ {
		if ok, _ := retryPolicy(ctx, nil, netErr); !ok {
			t.Fatalf("retry %d refused", i)
		}
	}
	if ok, _ := retryPolicy(ctx, nil, netErr); ok {
		t.Fatal("network error retried past budget")
	}
}

func TestRetryPolicy_PostTransportErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"connection failed before send", &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}, true},
		{"response lost after send", io.ErrUnexpectedEOF, false},
		{"connection lost during read", &net.OpError{Op: "read", Net: "tcp", Err: errors.New("connection reset")}, false},
		{"connection lost during write", &net.OpError{Op: "write", Net: "tcp", Err: errors.New("broken pipe")}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := withRetryState(context.Background(), http.MethodPost)
			got, err := retryPolicy(ctx, nil, tc.err)
			if got != tc.want {
				t.Fatalf("retry = %v, want %v", got, tc.want)
			}
			if !tc.want {
				if !errors.Is(err, tc.err) {
					t.Fatalf("want original transport error preserved, got %v", err)
				}
				if !strings.Contains(err.Error(), "check Sigma for the object and use terraform import if it was created before retrying") {
					t.Fatalf("want recovery guidance, got %v", err)
				}
			}
		})
	}
}
