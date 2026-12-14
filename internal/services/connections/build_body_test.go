package connections

import (
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/sigmacomputing/terraform-provider-sigma/internal/client"
)

func TestBuildBody(t *testing.T) {
	noErr := func(p path.Path, s, d string) { t.Fatalf("unexpected error at %s: %s", p, d) }
	plan := connectionModel{
		Name:          types.StringValue("wh"),
		DetailsJSON:   types.StringValue(`{"type":"snowflake","account":"a"}`),
		SchedulePool:  types.Int64Value(5),
		CatalogPool:   types.Int64Unknown(),
		ResultPool:    types.Int64Null(),
		TimeoutSecs:   types.Int64Value(600),
		FriendlyNames: types.BoolNull(),
	}
	cfg := plan
	cfg.CatalogPool = types.Int64Null()
	plan.ResultPool = types.Int64Value(8) // from state, not config: must not be sent
	body, ok := buildBody(plan, cfg, noErr)
	if !ok {
		t.Fatal("buildBody failed")
	}
	if body["name"] != "wh" || body["details"].(map[string]any)["type"] != "snowflake" {
		t.Errorf("name/details wrong: %v", body)
	}
	pool := body["poolSizes"].(map[string]any)
	if len(pool) != 1 || pool["schedulePoolSize"] != int64(5) {
		t.Errorf("only configured pool sizes should be sent: %v", pool)
	}
	if body["timeoutSecs"] != int64(600) {
		t.Errorf("timeoutSecs = %v", body["timeoutSecs"])
	}
	if _, set := body["useFriendlyNames"]; set {
		t.Error("unset use_friendly_names must be omitted")
	}

	cfg.SchedulePool, plan.TimeoutSecs = types.Int64Null(), types.Int64Null()
	body, _ = buildBody(plan, cfg, noErr)
	if _, set := body["poolSizes"]; set {
		t.Error("poolSizes must be omitted when no pool size is configured")
	}

	plan.DetailsJSON = types.StringValue("{not json")
	called := false
	if _, ok := buildBody(plan, cfg, func(path.Path, string, string) { called = true }); ok || !called {
		t.Error("invalid details_json must fail with a diagnostic")
	}

	plan.DetailsJSON = types.StringValue(`{}`)
	cfg.CatalogPool = types.Int64Value(0)
	called = false
	if _, ok := buildBody(plan, cfg, func(path.Path, string, string) { called = true }); ok || !called {
		t.Error("pool size below 1 must fail")
	}
}

func TestStaleDetails(t *testing.T) {
	a, b := types.StringValue(`{"a":1}`), types.StringValue(`{"a":2}`)
	cases := []struct {
		plan, cfg types.String
		want      bool
	}{
		{a, a, false},
		{a, b, true},                  // ignore_changes kept the old value
		{types.StringNull(), a, true}, // ignore_changes after import
		{types.StringUnknown(), a, false},
		{a, types.StringUnknown(), false},
	}
	for i, c := range cases {
		if got := staleDetails(c.plan, c.cfg); got != c.want {
			t.Errorf("case %d: got %v want %v", i, got, c.want)
		}
	}
}

func TestIntOr(t *testing.T) {
	v := 7.0
	if got := intOr(&v, types.Int64Value(1)); got.ValueInt64() != 7 {
		t.Errorf("server value should win, got %v", got)
	}
	if got := intOr(nil, types.Int64Value(3)); got.ValueInt64() != 3 {
		t.Errorf("known prior should be kept, got %v", got)
	}
	if got := intOr(nil, types.Int64Unknown()); !got.IsNull() {
		t.Errorf("unknown prior without server value should be null, got %v", got)
	}
}

func TestNeedsPut(t *testing.T) {
	state := connectionModel{
		Name:          types.StringValue("a"),
		DetailsJSON:   types.StringValue(`{"type":"snowflake"}`),
		SchedulePool:  types.Int64Value(8),
		CatalogPool:   types.Int64Value(8),
		ResultPool:    types.Int64Value(8),
		TimeoutSecs:   types.Int64Value(120),
		FriendlyNames: types.BoolValue(true),
	}
	rename := state
	rename.Name = types.StringValue("b")
	details := state
	details.DetailsJSON = types.StringValue(`{"type":"snowflake","warehouse":"x"}`)
	timeout := state
	timeout.TimeoutSecs = types.Int64Value(600)
	unknownDetails := state
	unknownDetails.DetailsJSON = types.StringUnknown()
	unknownSetting := rename
	unknownSetting.CatalogPool = types.Int64Unknown()
	imported := state // ignore_changes after import: details null in both
	imported.DetailsJSON = types.StringNull()
	importedRename := imported
	importedRename.Name = types.StringValue("b")

	for name, c := range map[string]struct {
		plan, state connectionModel
		want        bool
	}{
		"rename only":              {rename, state, false},
		"details change":           {details, state, true},
		"setting change":           {timeout, state, true},
		"unknown details":          {unknownDetails, state, true},
		"unknown setting":          {unknownSetting, state, false},
		"rename with null details": {importedRename, imported, false},
	} {
		if got := needsPut(c.plan, c.state); got != c.want {
			t.Errorf("%s: got %v want %v", name, got, c.want)
		}
	}
}

func TestConnectionGone(t *testing.T) {
	for _, tc := range []struct {
		name               string
		err                error
		gone, wantArchived bool
	}{
		{"live", nil, false, false},
		{"not found", &client.APIError{Status: 404}, true, false},
		// What Sigma returns for GET /v2/connections/{id} after DELETE (verified live).
		{"409 connection_archived", &client.APIError{Status: 409, Code: "connection_archived"}, true, true},
		{"409 inode_archived", &client.APIError{Status: 409, Code: "inode_archived"}, true, true},
		{"409 name conflict", &client.APIError{Status: 409, Code: "conflict_request"}, false, false},
		{"other error", &client.APIError{Status: 500}, false, false},
	} {
		gone, arch := connectionGone(tc.err)
		if gone != tc.gone || arch != tc.wantArchived {
			t.Errorf("%s: got (%v, %v), want (%v, %v)", tc.name, gone, arch, tc.gone, tc.wantArchived)
		}
	}
}

func TestPickArchived(t *testing.T) {
	at := func(h int) time.Time { return time.Date(2026, 12, 1, h, 0, 0, 0, time.UTC) }
	all := []connection{
		{ConnectionID: "live", Name: "wh", IsArchived: false, UpdatedAt: at(9)},
		{ConnectionID: "old", Name: "wh", IsArchived: true, UpdatedAt: at(1)},
		{ConnectionID: "new", Name: "wh", IsArchived: true, UpdatedAt: at(5)},
		{ConnectionID: "other", Name: "wh2", IsArchived: true, UpdatedAt: at(8)},
	}
	if got := pickArchived(all, "wh"); got != "new" {
		t.Errorf("got %q, want the most recently updated archived match", got)
	}
	if got := pickArchived(all, "missing"); got != "" {
		t.Errorf("got %q, want none", got)
	}
	if got := pickArchived(all[:1], "wh"); got != "" {
		t.Errorf("got %q, a live connection must not be restored", got)
	}
}
