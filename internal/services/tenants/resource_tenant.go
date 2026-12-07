// Package tenants implements sigma_tenant.
package tenants

import (
	"context"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/sigmacomputing/terraform-provider-sigma/internal/client"
)

var (
	_ resource.Resource                = (*tenantResource)(nil)
	_ resource.ResourceWithConfigure   = (*tenantResource)(nil)
	_ resource.ResourceWithImportState = (*tenantResource)(nil)
)

func NewResource() resource.Resource { return &tenantResource{} }

type tenantResource struct{ c *client.Client }

type tenantModel struct {
	ID            types.String `tfsdk:"id"`
	ParentOrgID   types.String `tfsdk:"parent_org_id"`
	Name          types.String `tfsdk:"name"`
	Slug          types.String `tfsdk:"slug"`
	CloudProvider types.String `tfsdk:"cloud_provider"`
	HostCloud     types.String `tfsdk:"tenant_cloud_provider"`
	HostRegion    types.String `tfsdk:"tenant_region"`
	APIURL        types.String `tfsdk:"tenant_api_url"`
	CreatedAt     types.String `tfsdk:"created_at"`
	UpdatedAt     types.String `tfsdk:"updated_at"`
}

type tenantResp struct {
	TenantOrganizationID   string    `json:"tenantOrganizationId"`
	ParentOrganizationID   string    `json:"parentOrganizationId"`
	TenantOrganizationName string    `json:"tenantOrganizationName"`
	TenantOrganizationSlug string    `json:"tenantOrganizationSlug"`
	CloudProvider          string    `json:"cloudProvider,omitempty"` // not in the spec; used only if present
	TenantCloudProvider    string    `json:"tenantCloudProvider,omitempty"`
	TenantRegion           string    `json:"tenantRegion,omitempty"`
	TenantAPIURL           string    `json:"tenantApiUrl,omitempty"`
	CreatedAt              time.Time `json:"createdAt"`
	UpdatedAt              time.Time `json:"updatedAt"`
}

type createTenantReq struct {
	TenantOrganizationName string  `json:"tenantOrganizationName"`
	TenantOrganizationSlug string  `json:"tenantOrganizationSlug"`
	CloudProvider          *string `json:"cloudProvider,omitempty"`
}

type patchTenantReq struct {
	TenantOrganizationName *string `json:"tenantOrganizationName,omitempty"`
	TenantOrganizationSlug *string `json:"tenantOrganizationSlug,omitempty"`
}

func (r *tenantResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_tenant"
}

func (r *tenantResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A Sigma tenant organization for embedded analytics. Tenants are child organizations provisioned under a parent org. `cloud_provider` is immutable after creation.",
		Attributes: map[string]schema.Attribute{
			"id":            schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"parent_org_id": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"name":          schema.StringAttribute{Required: true, Description: "Display name of the tenant organization."},
			"slug":          schema.StringAttribute{Required: true, Description: "URL identifier for the tenant organization. Must be unique within the parent org."},
			"cloud_provider": schema.StringAttribute{Optional: true, Computed: true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), stringplanmodifier.RequiresReplaceIf(replaceIfKnown,
					"Changing the cloud provider recreates the tenant.", "Changing the cloud provider recreates the tenant.")},
				Description: "Cloud provider to host the tenant in. One of: `aws`, `aws-au`, `aws-ca`, `aws-ch`, `aws-eu`, `aws-in`, `aws-uk`, `aws-us-a`, `azure-au`, `azure-ca`, `azure-eu`, `azure-uk`, `azure-us`, `gcp`, `gcp-uk`, `gcp-us`. Defaults to the parent org's cloud provider. Sigma doesn't return this value, so it's kept as configured; see `tenant_cloud_provider` and `tenant_region` for where the tenant is hosted."},
			"tenant_cloud_provider": schema.StringAttribute{Computed: true, Description: "Cloud provider the tenant organization is hosted on, as reported by Sigma.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"tenant_region": schema.StringAttribute{Computed: true, Description: "Region the tenant organization is hosted in, as reported by Sigma.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"tenant_api_url": schema.StringAttribute{Computed: true, Description: "Base URL of the tenant organization's REST API.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"created_at": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"updated_at": schema.StringAttribute{Computed: true},
		},
	}
}

func (r *tenantResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data", fmt.Sprintf("expected *client.Client, got %T", req.ProviderData))
		return
	}
	r.c = c
}

func (r *tenantResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan tenantModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := createTenantReq{
		TenantOrganizationName: plan.Name.ValueString(),
		TenantOrganizationSlug: plan.Slug.ValueString(),
	}
	if !plan.CloudProvider.IsNull() && !plan.CloudProvider.IsUnknown() {
		v := plan.CloudProvider.ValueString()
		body.CloudProvider = &v
	}
	var got tenantResp
	if err := r.c.Do(ctx, "POST", "/v2/tenants", body, &got); err != nil {
		resp.Diagnostics.AddError("Create tenant failed", err.Error())
		return
	}
	tenantToState(&got, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *tenantResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state tenantModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var got tenantResp
	if err := r.c.Do(ctx, "GET", "/v2/tenants/"+client.EscapeID(state.ID.ValueString()), nil, &got); err != nil {
		if client.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Read tenant failed", err.Error())
		return
	}
	tenantToState(&got, &state)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *tenantResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state tenantModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	patch := patchTenantReq{}
	if plan.Name.ValueString() != state.Name.ValueString() {
		v := plan.Name.ValueString()
		patch.TenantOrganizationName = &v
	}
	if plan.Slug.ValueString() != state.Slug.ValueString() {
		v := plan.Slug.ValueString()
		patch.TenantOrganizationSlug = &v
	}
	var got tenantResp
	method, body := "PATCH", any(patch)
	if patch.TenantOrganizationName == nil && patch.TenantOrganizationSlug == nil {
		method, body = "GET", nil // only cloud_provider was adopted after import; nothing to send
	}
	if err := r.c.Do(ctx, method, "/v2/tenants/"+client.EscapeID(state.ID.ValueString()), body, &got); err != nil {
		resp.Diagnostics.AddError("Update tenant failed", err.Error())
		return
	}
	tenantToState(&got, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *tenantResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state tenantModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.c.Do(ctx, "DELETE", "/v2/tenants/"+client.EscapeID(state.ID.ValueString()), nil, nil); err != nil && !client.IsNotFound(err) {
		resp.Diagnostics.AddError("Delete tenant failed", err.Error())
	}
}

func (r *tenantResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func tenantToState(t *tenantResp, dst *tenantModel) {
	dst.ID = types.StringValue(t.TenantOrganizationID)
	dst.ParentOrgID = types.StringValue(t.ParentOrganizationID)
	dst.Name = types.StringValue(t.TenantOrganizationName)
	dst.Slug = types.StringValue(t.TenantOrganizationSlug)
	switch {
	case t.CloudProvider != "":
		dst.CloudProvider = types.StringValue(t.CloudProvider)
	case dst.CloudProvider.IsUnknown() || dst.CloudProvider.ValueString() == "":
		dst.CloudProvider = types.StringNull() // not configured and not returned; older versions stored ""
	}
	dst.HostCloud = optString(t.TenantCloudProvider, dst.HostCloud)
	dst.HostRegion = optString(t.TenantRegion, dst.HostRegion)
	dst.APIURL = optString(t.TenantAPIURL, dst.APIURL)
	dst.CreatedAt = types.StringValue(t.CreatedAt.Format("2006-01-02T15:04:05Z07:00"))
	dst.UpdatedAt = types.StringValue(t.UpdatedAt.Format("2006-01-02T15:04:05Z07:00"))
}

// optString uses the server value when present, else keeps a known prior value (null if unknown).
func optString(v string, prior types.String) types.String {
	if v != "" {
		return types.StringValue(v)
	}
	if prior.IsUnknown() {
		return types.StringNull()
	}
	return prior
}

// replaceIfKnown replaces only on a real change between two known values; null, "" (older versions) and unknown never replace.
func replaceIfKnown(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
	resp.RequiresReplace = !req.StateValue.IsNull() && req.StateValue.ValueString() != "" &&
		!req.PlanValue.IsUnknown() && !req.PlanValue.IsNull()
}
