package tenants

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestReplaceIfKnown(t *testing.T) {
	cases := []struct {
		name        string
		state, plan types.String
		want        bool
	}{
		{"real change", types.StringValue("aws"), types.StringValue("gcp"), true},
		{"after import", types.StringNull(), types.StringValue("aws"), false},
		{"older versions stored empty", types.StringValue(""), types.StringValue("aws"), false},
		{"unknown during rename", types.StringValue(""), types.StringUnknown(), false},
		{"removed from config", types.StringValue("aws"), types.StringNull(), false},
	}
	for _, tc := range cases {
		resp := &stringplanmodifier.RequiresReplaceIfFuncResponse{}
		replaceIfKnown(context.Background(), planmodifier.StringRequest{StateValue: tc.state, PlanValue: tc.plan}, resp)
		if resp.RequiresReplace != tc.want {
			t.Errorf("%s: replace = %v, want %v", tc.name, resp.RequiresReplace, tc.want)
		}
	}
}

func TestTenantToState(t *testing.T) {
	// Response without cloudProvider or hosting fields keeps known prior values.
	dst := tenantModel{CloudProvider: types.StringValue("aws-eu"), HostRegion: types.StringValue("eu-west-1"),
		HostCloud: types.StringUnknown(), APIURL: types.StringValue("https://api.example")}
	tenantToState(&tenantResp{TenantOrganizationID: "t1", TenantCloudProvider: "aws"}, &dst)
	if dst.CloudProvider.ValueString() != "aws-eu" {
		t.Errorf("configured cloud_provider must be kept, got %v", dst.CloudProvider)
	}
	if dst.HostCloud.ValueString() != "aws" || dst.HostRegion.ValueString() != "eu-west-1" || dst.APIURL.ValueString() != "https://api.example" {
		t.Errorf("hosting fields: got %v %v %v", dst.HostCloud, dst.HostRegion, dst.APIURL)
	}

	// "" from older provider versions becomes null.
	dst = tenantModel{CloudProvider: types.StringValue(""), HostCloud: types.StringUnknown(),
		HostRegion: types.StringUnknown(), APIURL: types.StringUnknown()}
	tenantToState(&tenantResp{TenantOrganizationID: "t1"}, &dst)
	if !dst.CloudProvider.IsNull() || !dst.HostCloud.IsNull() {
		t.Errorf("want nulls, got cloud_provider=%v tenant_cloud_provider=%v", dst.CloudProvider, dst.HostCloud)
	}
}
