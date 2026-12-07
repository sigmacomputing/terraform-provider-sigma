package user_attributes

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestBuildPatch(t *testing.T) {
	state := uaModel{Name: types.StringValue("region"), Description: types.StringValue("d"), DefaultValue: types.StringValue("us")}

	if p := buildPatch(state, state); len(p) != 0 {
		t.Errorf("no changes should send nothing, got %v", p)
	}

	plan := state
	plan.Name = types.StringValue("geo")
	plan.Description = types.StringUnknown()
	p := buildPatch(plan, state)
	if p["userAttributeName"] != "geo" || len(p) != 1 {
		t.Errorf("rename only, got %v", p)
	}

	plan = state
	plan.DefaultValue = types.StringValue("eu")
	if dv, ok := buildPatch(plan, state)["defaultValue"].(defaultValue); !ok || dv.Val != "eu" || dv.Type != "string" {
		t.Errorf("changed default, got %v", buildPatch(plan, state))
	}

	plan.DefaultValue = types.StringNull()
	p = buildPatch(plan, state)
	if v, ok := p["defaultValue"]; !ok || v != nil {
		t.Errorf("removed default must be sent as null, got %v", p)
	}

	plan = state
	plan.Description = types.StringValue("")
	if p := buildPatch(plan, state); p["description"] != "" || len(p) != 1 {
		t.Errorf("removed description must be sent as empty, got %v", p)
	}
}
