package client

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A GOAWAY may cover a stream whose write has already committed. The HTTP/2
// transport handles streams that the peer says it did not process; the outer
// retry loop must not replay a POST once an ambiguous error escapes it.
func TestDo_GOAWAYAfterProcessingRequest(t *testing.T) {
	for _, tc := range []struct {
		method    string
		wantCalls int32
	}{
		{http.MethodPost, 1},
		{http.MethodGet, 2},
	} {
		t.Run(tc.method, func(t *testing.T) {
			type connectionKey struct{}
			var calls atomic.Int32
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
				if req.ProtoMajor != 2 {
					t.Error("request did not use HTTP/2")
				}
				if _, err := io.Copy(io.Discard, req.Body); err != nil {
					t.Errorf("reading request: %v", err)
				}
				// Model a completed application operation before the connection
				// closes, with no HTTP response available to the client.
				calls.Add(1)
				conn := req.Context().Value(connectionKey{}).(net.Conn)
				// HTTP/2 GOAWAY, LastStreamID=1 (the request was received),
				// ENHANCE_YOUR_CALM=0xb, and empty debug data.
				frame := []byte{0, 0, 8, 7, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 11}
				if _, err := conn.Write(frame); err != nil {
					t.Errorf("sending GOAWAY: %v", err)
				}
				_ = conn.Close()
			}))
			server.EnableHTTP2 = true
			server.Config.ConnContext = func(ctx context.Context, conn net.Conn) context.Context {
				return context.WithValue(ctx, connectionKey{}, conn)
			}
			server.StartTLS()
			defer server.Close()

			c := newTestClientNoAuth(server.URL)
			c.http.HTTPClient.Transport = server.Client().Transport
			c.http.RetryMax = 1
			c.http.RetryWaitMin = time.Millisecond
			c.http.RetryWaitMax = time.Millisecond
			applyRetryPolicy(c.http)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			err := c.Do(ctx, tc.method, "/v2/example", map[string]string{"name": "example"}, nil)
			if err == nil || !strings.Contains(err.Error(), "ENHANCE_YOUR_CALM") {
				t.Fatalf("want the GOAWAY error, got %v", err)
			}
			if tc.method == http.MethodPost && !strings.Contains(err.Error(), "request may have completed") {
				t.Fatalf("want the uncertain POST outcome explained, got %v", err)
			}
			if got := calls.Load(); got != tc.wantCalls {
				t.Fatalf("operation executed %d times, want %d", got, tc.wantCalls)
			}
		})
	}
}

func TestDo_GOAWAYUnprocessedPOSTRetriedByTransport(t *testing.T) {
	type connectionKey struct{}
	var attempts, creates atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if _, err := io.Copy(io.Discard, req.Body); err != nil {
			t.Errorf("reading request: %v", err)
		}
		if req.Method == http.MethodGet {
			_, _ = io.WriteString(w, "{}")
			return
		}
		if attempts.Add(1) == 1 {
			// The preceding GET used stream 1. Reject stream 3 before
			// applying the POST, explicitly declaring LastStreamID=1.
			conn := req.Context().Value(connectionKey{}).(net.Conn)
			frame := []byte{0, 0, 8, 7, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 11}
			if _, err := conn.Write(frame); err != nil {
				t.Errorf("sending GOAWAY: %v", err)
			}
			_ = conn.Close()
			return
		}
		creates.Add(1)
		_, _ = io.WriteString(w, "{}")
	}))
	server.EnableHTTP2 = true
	server.Config.ConnContext = func(ctx context.Context, conn net.Conn) context.Context {
		return context.WithValue(ctx, connectionKey{}, conn)
	}
	server.StartTLS()
	defer server.Close()

	c := newTestClientNoAuth(server.URL)
	c.http.HTTPClient.Transport = server.Client().Transport
	// No application retries: the HTTP/2 transport must handle the
	// explicitly unprocessed stream itself.
	c.http.RetryMax = 0
	applyRetryPolicy(c.http)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.Do(ctx, http.MethodGet, "/v2/example", nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.Do(ctx, http.MethodPost, "/v2/example", map[string]string{"name": "example"}, nil); err != nil {
		t.Fatalf("safe transport retry failed: %v", err)
	}
	if attempts.Load() != 2 || creates.Load() != 1 {
		t.Fatalf("POST attempts = %d, creates = %d; want 2 and 1", attempts.Load(), creates.Load())
	}
}
