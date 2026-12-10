package user_attributes

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/sigmacomputing/terraform-provider-sigma/internal/client"
)

// lossyUA mimics Sigma: each assignment POST is a read-modify-write of the
// whole set, so concurrent POSTs overwrite each other but all return 200.
type lossyUA struct {
	mu    sync.Mutex
	set   map[string]string
	drops int // POSTs to silently drop
	posts int
}

func (f *lossyUA) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v2/auth/token":
			_, _ = w.Write([]byte(`{"access_token":"t","token_type":"bearer","expires_in":3600}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/teams"):
			var body assignmentsBody[teamAssignment]
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.mu.Lock()
			f.posts++
			drop := f.drops > 0
			if drop {
				f.drops--
			}
			snap := make(map[string]string, len(f.set))
			for k, v := range f.set {
				snap[k] = v
			}
			f.mu.Unlock()
			time.Sleep(5 * time.Millisecond) // widen the race window
			if !drop {
				for _, a := range body.Assignments {
					snap[a.TeamID] = a.Value.Val
				}
				f.mu.Lock()
				f.set = snap
				f.mu.Unlock()
			}
			_, _ = w.Write([]byte(`{}`))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/teams"):
			f.mu.Lock()
			page := client.Page[teamAssignment]{}
			for k, v := range f.set {
				page.Entries = append(page.Entries, teamAssignment{TeamID: k, Value: defaultValue{Val: v, Type: "string"}})
			}
			f.mu.Unlock()
			_ = json.NewEncoder(w).Encode(page)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func newLossy(t *testing.T, drops int) (*lossyUA, *teamAssignmentResource) {
	f := &lossyUA{set: map[string]string{}, drops: drops}
	srv := httptest.NewServer(f.handler(t))
	t.Cleanup(srv.Close)
	c, err := client.New(context.Background(), client.Config{BaseURL: srv.URL, ClientID: "id", ClientSecret: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	return f, &teamAssignmentResource{c: c}
}

func plan(team, val string) *teamAssignmentModel {
	return &teamAssignmentModel{UserAttributeID: types.StringValue("ua1"), TeamID: types.StringValue(team), Value: types.StringValue(val)}
}

// TestTeamAssignment_ConcurrentWritesAllLand: 20 parallel creates on one UA
// must all survive (field report: only 10 of 20 kept).
func TestTeamAssignment_ConcurrentWritesAllLand(t *testing.T) {
	f, r := newLossy(t, 0)
	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs <- r.upsert(context.Background(), plan(fmt.Sprintf("team-%d", i), "v"))
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(f.set) != 20 {
		t.Fatalf("kept %d of 20 assignments", len(f.set))
	}
}

// TestTeamAssignment_DroppedWriteIsRePosted: a silently dropped POST is retried.
func TestTeamAssignment_DroppedWriteIsRePosted(t *testing.T) {
	f, r := newLossy(t, 1)
	if err := r.upsert(context.Background(), plan("team-a", "v")); err != nil {
		t.Fatal(err)
	}
	if f.posts != 2 || f.set["team-a"] != "v" {
		t.Fatalf("posts=%d set=%v", f.posts, f.set)
	}
}

// TestTeamAssignment_PersistentLossErrors: never report success for a write that didn't land.
func TestTeamAssignment_PersistentLossErrors(t *testing.T) {
	_, r := newLossy(t, 2)
	err := r.upsert(context.Background(), plan("team-a", "v"))
	if err == nil || !strings.Contains(err.Error(), "not visible") {
		t.Fatalf("want not-visible error, got %v", err)
	}
}
