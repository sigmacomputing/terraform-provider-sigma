package connections

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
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
	body, ok := buildBody(plan, noErr)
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

	plan.SchedulePool, plan.TimeoutSecs = types.Int64Null(), types.Int64Null()
	body, _ = buildBody(plan, noErr)
	if _, set := body["poolSizes"]; set {
		t.Error("poolSizes must be omitted when no pool size is configured")
	}

	plan.DetailsJSON = types.StringValue("{not json")
	called := false
	if _, ok := buildBody(plan, func(path.Path, string, string) { called = true }); ok || !called {
		t.Error("invalid details_json must fail with a diagnostic")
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
