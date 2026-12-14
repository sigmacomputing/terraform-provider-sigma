package tenants

import (
	"context"
	"fmt"
	"net/url"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/sigmacomputing/terraform-provider-sigma/internal/client"
)

var (
	_ datasource.DataSource              = (*tenantsDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*tenantsDataSource)(nil)
)

func NewTenantsDataSource() datasource.DataSource { return &tenantsDataSource{} }

type tenantsDataSource struct{ c *client.Client }

type tenantsDSModel struct {
	Search  types.String    `tfsdk:"search"`
	Tenants []tenantDSEntry `tfsdk:"tenants"`
}

type tenantDSEntry struct {
	ID                  types.String `tfsdk:"id"`
	Name                types.String `tfsdk:"name"`
	Slug                types.String `tfsdk:"slug"`
	ParentOrgID         types.String `tfsdk:"parent_org_id"`
	TenantCloudProvider types.String `tfsdk:"tenant_cloud_provider"`
	TenantRegion        types.String `tfsdk:"tenant_region"`
	TenantAPIURL        types.String `tfsdk:"tenant_api_url"`
	CreatedAt           types.String `tfsdk:"created_at"`
	UpdatedAt           types.String `tfsdk:"updated_at"`
}

func (d *tenantsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_tenants"
}

func (d *tenantsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	computed := func(desc string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, Description: desc}
	}
	resp.Schema = schema.Schema{
		Description: "List the tenant organizations under this organization. Use `search` to filter by name or slug.",
		Attributes: map[string]schema.Attribute{
			"search": schema.StringAttribute{Optional: true, Description: "Return only tenants whose name or slug matches this text, as filtered by Sigma."},
			"tenants": schema.ListNestedAttribute{
				Computed: true,
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"id":                    computed("Tenant organization ID."),
						"name":                  computed("Display name of the tenant organization."),
						"slug":                  computed("URL identifier for the tenant organization."),
						"parent_org_id":         computed("ID of the parent organization."),
						"tenant_cloud_provider": computed("Cloud provider the tenant organization is hosted on, as reported by Sigma."),
						"tenant_region":         computed("Region the tenant organization is hosted in, as reported by Sigma."),
						"tenant_api_url":        computed("Base URL of the tenant organization's REST API."),
						"created_at":            computed("When the tenant was created (RFC 3339)."),
						"updated_at":            computed("When the tenant was last updated (RFC 3339)."),
					},
				},
			},
		},
	}
}

func (d *tenantsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data", fmt.Sprintf("expected *client.Client, got %T", req.ProviderData))
		return
	}
	d.c = c
}

func (d *tenantsDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg tenantsDSModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	all, err := listTenants(ctx, d.c, cfg.Search.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("List tenants failed", err.Error())
		return
	}
	cfg.Tenants = make([]tenantDSEntry, 0, len(all))
	for _, t := range all {
		cfg.Tenants = append(cfg.Tenants, tenantDSEntry{
			ID:                  types.StringValue(t.TenantOrganizationID),
			Name:                types.StringValue(t.TenantOrganizationName),
			Slug:                types.StringValue(t.TenantOrganizationSlug),
			ParentOrgID:         types.StringValue(t.ParentOrganizationID),
			TenantCloudProvider: types.StringValue(t.TenantCloudProvider),
			TenantRegion:        types.StringValue(t.TenantRegion),
			TenantAPIURL:        types.StringValue(t.TenantAPIURL),
			CreatedAt:           types.StringValue(t.CreatedAt.Format(time.RFC3339)),
			UpdatedAt:           types.StringValue(t.UpdatedAt.Format(time.RFC3339)),
		})
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &cfg)...)
}

// listTenants drains GET /v2/tenants, optionally filtered by Sigma's search.
func listTenants(ctx context.Context, c *client.Client, search string) ([]tenantResp, error) {
	q := url.Values{}
	if search != "" {
		q.Set("search", search)
	}
	return client.ListAllPageToken[tenantResp](ctx, c, "/v2/tenants", q)
}
