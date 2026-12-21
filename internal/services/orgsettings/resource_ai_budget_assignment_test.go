package orgsettings_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/sigmacomputing/terraform-provider-sigma/internal/acctest"
)

// fakeAIBudgets is an in-memory /v2/organizations/settings/aiBudgets/assignments.
type fakeAIBudgets struct {
	mu     sync.Mutex
	byID   map[string]map[string]any
	posts  []map[string]any
	gets   int
	nextID int
}

func assigneeKey(a map[string]any) string {
	return fmt.Sprint(a["type"], ":", a["memberId"], a["teamId"], a["accountTypeId"])
}

func (f *fakeAIBudgets) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	const base = "/v2/organizations/settings/aiBudgets/assignments"
	switch {
	case r.URL.Path == "/v2/auth/token":
		_, _ = w.Write([]byte(`{"access_token":"t","token_type":"bearer","expires_in":3600}`))
	case r.URL.Path == base && r.Method == "POST":
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.posts = append(f.posts, body)
		in := body["assignee"].(map[string]any)
		a := map[string]any{"type": in["type"]}
		for _, k := range []string{"memberId", "teamId", "accountTypeId"} {
			if v, ok := in[k]; ok {
				a[k] = v
			}
		}
		if in["type"] == "team" {
			a["precedence"] = "m"
		}
		var rec map[string]any
		for _, e := range f.byID {
			if assigneeKey(e["assignee"].(map[string]any)) == assigneeKey(a) {
				rec = e
			}
		}
		if rec == nil {
			f.nextID++
			rec = map[string]any{"assignmentId": fmt.Sprintf("as%d", f.nextID), "createdAt": "2026-12-21T00:00:00Z"}
			f.byID[rec["assignmentId"].(string)] = rec
		}
		rec["assignee"] = a
		rec["monthlyBudgetCents"] = body["monthlyBudgetCents"]
		rec["updatedAt"] = fmt.Sprintf("2026-12-21T00:00:%02dZ", len(f.posts))
		_ = json.NewEncoder(w).Encode(rec)
	case r.URL.Path == base && r.Method == "GET":
		f.gets++
		q := r.URL.Query()
		entries := []map[string]any{}
		for _, e := range f.byID {
			a := e["assignee"].(map[string]any)
			if t := q.Get("type"); t != "" && a["type"] != t {
				continue
			}
			if v := q.Get("teamId"); v != "" && a["teamId"] != v {
				continue
			}
			if v := q.Get("memberId"); v != "" && a["memberId"] != v {
				continue
			}
			if v := q.Get("accountTypeId"); v != "" && a["accountTypeId"] != v {
				continue
			}
			entries = append(entries, e)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"entries": entries})
	case strings.HasPrefix(r.URL.Path, base+"/") && r.Method == "DELETE":
		id := strings.TrimPrefix(r.URL.Path, base+"/")
		if _, ok := f.byID[id]; !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"not found"}`))
			return
		}
		delete(f.byID, id)
		_, _ = w.Write([]byte(`{}`))
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"no route"}`))
	}
}

func fakeProvider(url string) string {
	return fmt.Sprintf(`
provider "sigma" {
  base_url      = %q
  client_id     = "id"
  client_secret = "secret"
}
`, url)
}

func TestAIBudgetAssignment_Lifecycle(t *testing.T) {
	f := &fakeAIBudgets{byID: map[string]map[string]any{}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	cfg := func(cents int) string {
		return fakeProvider(srv.URL) + fmt.Sprintf(`
resource "sigma_ai_budget_assignment" "team" {
  team_id              = "team-1"
  monthly_budget_cents = %d
  team_position        = "first"
}

resource "sigma_ai_budget_assignment" "acct" {
  account_type_id      = "at-1"
  monthly_budget_cents = 100
}
`, cents)
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: cfg(2500),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("sigma_ai_budget_assignment.team", "id"),
					resource.TestCheckResourceAttr("sigma_ai_budget_assignment.team", "monthly_budget_cents", "2500"),
					resource.TestCheckResourceAttr("sigma_ai_budget_assignment.team", "team_precedence", "m"),
					resource.TestCheckNoResourceAttr("sigma_ai_budget_assignment.acct", "team_precedence"),
					resource.TestCheckResourceAttr("sigma_ai_budget_assignment.acct", "account_type_id", "at-1"),
				),
			},
			{
				Config: cfg(4000),
				Check:  resource.TestCheckResourceAttr("sigma_ai_budget_assignment.team", "monthly_budget_cents", "4000"),
			},
			{
				ResourceName:            "sigma_ai_budget_assignment.team",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"team_position"},
			},
		},
	})
	var teamPosts []map[string]any
	for _, p := range f.posts {
		if p["assignee"].(map[string]any)["type"] == "team" {
			teamPosts = append(teamPosts, p)
		}
	}
	if len(teamPosts) != 2 {
		t.Fatalf("want 2 team POSTs (create + update), got %d", len(teamPosts))
	}
	if pos, _ := teamPosts[0]["assignee"].(map[string]any)["position"].(map[string]any); pos["type"] != "first" {
		t.Errorf("create must send position first, got %v", teamPosts[0]["assignee"])
	}
	if _, ok := teamPosts[1]["assignee"].(map[string]any)["position"]; ok {
		t.Errorf("update must not resend position, got %v", teamPosts[1]["assignee"])
	}
	if len(f.byID) != 0 {
		t.Errorf("destroy left %d assignments", len(f.byID))
	}
}

func TestAIBudgetAssignment_OneListPerRefresh(t *testing.T) {
	f := &fakeAIBudgets{byID: map[string]map[string]any{}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	cfg := fakeProvider(srv.URL) + `
resource "sigma_ai_budget_assignment" "m" {
  count                = 5
  member_id            = "u-${count.index}"
  monthly_budget_cents = 100
}
`
	var gets int
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg},
			{
				PreConfig: func() { f.mu.Lock(); f.gets = 0; f.mu.Unlock() },
				Config:    cfg,
				PlanOnly:  true,
			},
			{
				PreConfig: func() { f.mu.Lock(); gets = f.gets; f.mu.Unlock() },
				Config:    cfg,
				PlanOnly:  true,
			},
		},
	})
	if gets == 0 || gets >= 5 {
		t.Errorf("refreshing 5 assignments made %d list calls; want one per provider run", gets)
	}
}

func TestAIBudgetAssignment_RemovedOutOfBand(t *testing.T) {
	f := &fakeAIBudgets{byID: map[string]map[string]any{}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	cfg := fakeProvider(srv.URL) + `
resource "sigma_ai_budget_assignment" "m" {
  member_id            = "u-1"
  monthly_budget_cents = 100
}
`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg},
			{
				PreConfig: func() {
					f.mu.Lock()
					f.byID = map[string]map[string]any{}
					f.mu.Unlock()
				},
				Config:             cfg,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

func TestAIBudgetAssignment_Validation(t *testing.T) {
	cases := map[string]struct{ body, err string }{
		"none":       {`monthly_budget_cents = 1`, `exactly one of member_id`},
		"two":        {"member_id = \"u\"\n  team_id = \"t\"\n  monthly_budget_cents = 1", `exactly one of member_id`},
		"zero cents": {"member_id = \"u\"\n  monthly_budget_cents = 0", `Must be from 1 to`},
		"too many":   {"member_id = \"u\"\n  monthly_budget_cents = 1844674407371", `Must be from 1 to`},
		"bad pos":    {"team_id = \"t\"\n  team_position = \"middle\"\n  monthly_budget_cents = 1", "`first` or `last`"},
		"pos member": {"member_id = \"u\"\n  team_position = \"first\"\n  monthly_budget_cents = 1", `only applies to team`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
				Steps: []resource.TestStep{{
					Config:      fakeProvider("http://127.0.0.1:1") + "resource \"sigma_ai_budget_assignment\" \"x\" {\n  " + tc.body + "\n}\n",
					PlanOnly:    true,
					ExpectError: regexp.MustCompile(regexp.QuoteMeta(tc.err)),
				}},
			})
		})
	}
}

// Assigns a budget to a throwaway team in the sandbox org; gated on SIGMA_TEST_AI_BUDGETS=1.
func TestAccAIBudgetAssignment_basic(t *testing.T) {
	if os.Getenv("SIGMA_TEST_AI_BUDGETS") != "1" {
		t.Skip("SIGMA_TEST_AI_BUDGETS=1 not set; skipping AI budget assignment test")
	}
	name := acctest.AccRandName("tf-acc-aibudget")
	cfg := func(cents int) string {
		return fmt.Sprintf(`
resource "sigma_team" "t" {
  name = %q
}

resource "sigma_ai_budget_assignment" "test" {
  team_id              = sigma_team.t.id
  monthly_budget_cents = %d
  team_position        = "last"
}
`, name, cents)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: cfg(1500),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("sigma_ai_budget_assignment.test", "id"),
					resource.TestCheckResourceAttr("sigma_ai_budget_assignment.test", "monthly_budget_cents", "1500"),
					resource.TestCheckResourceAttrSet("sigma_ai_budget_assignment.test", "team_precedence"),
				),
			},
			{
				Config: cfg(2500),
				Check:  resource.TestCheckResourceAttr("sigma_ai_budget_assignment.test", "monthly_budget_cents", "2500"),
			},
			{
				ResourceName:            "sigma_ai_budget_assignment.test",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"team_position"},
			},
		},
	})
}
