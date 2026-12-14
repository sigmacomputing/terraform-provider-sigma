// Package connections implements sigma_connection, sigma_connection_grant,
// and sigma_connection_path_grant.
//
// Sigma's POST /v2/connections request body has a polymorphic `details` field
// (oneOf per warehouse type: Postgres, Redshift, AlloyDB, BigQuery, Snowflake,
// MySQL, Databricks, etc., each with different credential shapes including
// nested oneOf for password vs. AWS Secrets Manager). Modeling every variant
// as a typed Terraform schema would 10x the surface; instead the provider
// accepts `details_json` as a JSON string and forwards it verbatim. Users
// build the right shape per Sigma's API docs. Phase 2 may add typed sub-blocks
// for the most common warehouses if there's demand.
//
// Behavior worth knowing (verified end-to-end against AWS US West sandbox):
//
//   - The API STRIPS credentials from GET responses. Reads cannot refresh
//     details_json; we leave the user's last-applied value in state.
//
//   - Importing an existing connection populates id/name/type/etc. from GET
//     but leaves details_json blank, so the next plan re-sends it from config.
//
//   - For Snowflake, the canonical field inside details is `account` (or
//     `server`, which works as a synonym). `host` is REJECTED for Snowflake
//     despite the OAS oneOf treating it as interchangeable. Sigma appends
//     `.snowflakecomputing.com` server-side, so pass the raw `<org>-<acct>`
//     form, never the FQDN.
//
//   - Name-only changes use the deprecated PATCH, which never re-sends
//     credentials. Details or settings changes use PUT, which needs the full
//     `details`, so details_json must be in the plan.
//
//   - Verified types via real warehouses: snowflake, databricks, postgres,
//     bigQuery, mysql. Redshift and alloydb verified protocol-compatibly via
//     a Postgres-protocol target. SQL Server / Azure SQL DB and Starburst
//     are NOT currently usable through `POST /v2/connections` — Sigma's
//     public REST API has gaps for those (SIG-99778). The UI works.
package connections

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/sigmacomputing/terraform-provider-sigma/internal/client"
)

var (
	_ resource.Resource                = (*connectionResource)(nil)
	_ resource.ResourceWithConfigure   = (*connectionResource)(nil)
	_ resource.ResourceWithImportState = (*connectionResource)(nil)
)

func NewResource() resource.Resource { return &connectionResource{} }

type connectionResource struct{ c *client.Client }

type connectionModel struct {
	ID             types.String `tfsdk:"id"`
	OrganizationID types.String `tfsdk:"organization_id"`
	Name           types.String `tfsdk:"name"`
	Type           types.String `tfsdk:"type"`
	DetailsJSON    types.String `tfsdk:"details_json"`
	UseOauth       types.Bool   `tfsdk:"use_oauth"`
	OauthClientID  types.String `tfsdk:"oauth_client_id"`
	OauthJwkSetID  types.String `tfsdk:"oauth_jwk_set_id"`
	RoleSwitching  types.String `tfsdk:"role_switching"`
	IsSample       types.Bool   `tfsdk:"is_sample"`
	IsAuditLog     types.Bool   `tfsdk:"is_audit_log"`
	SchedulePool   types.Int64  `tfsdk:"schedule_pool_size"`
	CatalogPool    types.Int64  `tfsdk:"catalog_pool_size"`
	ResultPool     types.Int64  `tfsdk:"result_pool_size"`
	TimeoutSecs    types.Int64  `tfsdk:"timeout_secs"`
	FriendlyNames  types.Bool   `tfsdk:"use_friendly_names"`
	CreatedAt      types.String `tfsdk:"created_at"`
	UpdatedAt      types.String `tfsdk:"updated_at"`
	RestoreArch    types.Bool   `tfsdk:"restore_archived"`
}

func (r *connectionResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_connection"
}

func (r *connectionResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: `A Sigma data connection.

**Credentials in ` + "`details_json`" + ` are write-only.** They are sent to Sigma on create/update but never read back — the API strips them from GET responses.

**Details and settings changes re-send ` + "`details_json`" + `.** Sigma's update endpoint (PUT) replaces the connection's details, so changing ` + "`details_json`" + ` or a setting sends ` + "`name`" + ` and the full ` + "`details_json`" + ` from your configuration, including credentials. A rename alone sends only the new name.

**Importing an existing connection:** ` + "`details_json`" + ` cannot be recovered from the server. After import, the next plan proposes setting ` + "`details_json`" + ` from your config, which re-sends the same details and is harmless. To manage only the name and grants of a connection whose credentials you don't hold, set ` + "`lifecycle { ignore_changes = [details_json] }`" + `: renames still work. Changing a setting needs the full details, so while ` + "`details_json`" + ` is ignored it fails unless your configured ` + "`details_json`" + ` matches what Terraform last sent (never true after an import), rather than re-send stale details.

**Other connection types and options:** ` + "`details_json`" + ` is forwarded as-is, so any type or option in Sigma's API works without a provider change, including ` + "`clickHouse`" + `, ` + "`sshTunnel`" + ` (` + "`{host, port}`" + `, for private networks), ` + "`tlsServerName`" + `, and ` + "`jwkSetId`" + ` with ` + "`useJwt = true`" + `.

**Snowflake host/account/server quirk:** despite Sigma's OpenAPI listing ` + "`host`, `account`, and `server`" + ` as interchangeable, in practice for Snowflake the canonical field is ` + "`account`" + ` and Sigma appends ` + "`.snowflakecomputing.com`" + ` server-side. Pass the raw ` + "`<orgname>-<accountname>`" + ` form (no FQDN suffix) — passing the FQDN double-appends and fails with ` + "`Could not connect to host`" + `. ` + "`server`" + ` works as a synonym for ` + "`account`" + `; ` + "`host`" + ` is rejected.

**Azure SQL DB / SQL Server is not currently API-manageable.** Sigma's UI distinguishes ` + "`Azure SQL DB`" + ` (EngineEdition 5) from ` + "`SQL Server 2022`" + ` (EngineEditions 1–4 with ProductMajorVersion 16.x, or 8 for Managed Instance) as two distinct connection types, but the public REST API exposes only ` + "`type: \"sqlserver\"`" + `. Posting to ` + "`/v2/connections`" + ` with this type returns ` + "`Could not connect to database`" + ` even with valid creds and an open firewall — Sigma's API is likely routing the request to the SQL Server 2022 driver regardless of the target's EngineEdition. Tracked at SIG-99778. Workaround: create SQL Server connections in the Sigma UI; this provider can manage everything else (members, teams, grants on those connections, etc.) while the API gap is closed.

**Starburst / Trino / Presto is not exposed by Sigma's public REST API.** Despite UI support, ` + "`POST /v2/connections`" + ` rejects these type values at schema validation. Tracked at SIG-99778.`,
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"organization_id": schema.StringAttribute{Computed: true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"name": schema.StringAttribute{Required: true, Description: "Connection name."},
			"restore_archived": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				Description: "On create, if an archived connection with this `name` exists (for example, one deleted in the Sigma UI), restore it instead of creating a new one. Restoring keeps the connection ID, so workbooks, data models and grants built on it keep working; its details and settings are replaced from this configuration. If several archived connections share the name, the most recently updated one is restored. Set to `false` to always create a new connection. Defaults to `true`."},
			"type": schema.StringAttribute{Computed: true,
				Description: "Warehouse type (e.g. `postgres`, `snowflake`, `bigQuery`). Derived from `details_json.type`."},
			"details_json": schema.StringAttribute{
				Required:    true,
				Sensitive:   true,
				Description: "JSON-encoded connection details object per Sigma's POST /v2/connections oneOf schema. Write-only: never returned by GET, so refresh leaves the state value unchanged (no drift detection on this field). For Snowflake, set `account` to the raw `<orgname>-<accountname>` (Sigma appends `.snowflakecomputing.com`). For Snowflake OAuth connections, set `roleSwitching` (`allRoles` or `disabled`) inside this blob to control whether users may switch roles when running queries; the configured value is surfaced read-only on `role_switching`.",
			},
			"use_oauth": schema.BoolAttribute{Computed: true},
			"oauth_client_id": schema.StringAttribute{Computed: true,
				Description: "OAuth client ID configured on this connection, if any. Read-only (not part of the create body)."},
			"oauth_jwk_set_id": schema.StringAttribute{Computed: true,
				Description: "JWK set signing JWT bearer assertions for this connection, if any. Read-only — set it via `jwkSetId` (with `useJwt = true`) inside `details_json`."},
			"role_switching": schema.StringAttribute{Computed: true,
				Description: "For Snowflake OAuth connections, whether users may switch roles when running queries (`allRoles` or `disabled`). Read-only — set it via `roleSwitching` inside `details_json`. Empty for non-Snowflake-OAuth connections."},
			"schedule_pool_size": schema.Int64Attribute{Optional: true, Computed: true,
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
				Description:   "Maximum concurrent queries for scheduled workloads. Unset keeps Sigma's current value; removing it later does not reset it."},
			"catalog_pool_size": schema.Int64Attribute{Optional: true, Computed: true,
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
				Description:   "Maximum concurrent queries for catalog workloads. Unset keeps Sigma's current value; removing it later does not reset it."},
			"result_pool_size": schema.Int64Attribute{Optional: true, Computed: true,
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
				Description:   "Maximum concurrent queries for result cache workloads. Unset keeps Sigma's current value; removing it later does not reset it."},
			"timeout_secs": schema.Int64Attribute{Optional: true, Computed: true,
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
				Description:   "Default query timeout, in seconds. Unset keeps Sigma's current value; removing it later does not reset it."},
			"use_friendly_names": schema.BoolAttribute{Optional: true, Computed: true,
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
				Description:   "Whether Sigma shows friendly names for tables and columns. Unset keeps Sigma's current value; removing it later does not reset it."},
			"is_sample":    schema.BoolAttribute{Computed: true},
			"is_audit_log": schema.BoolAttribute{Computed: true},
			"created_at":   schema.StringAttribute{Computed: true},
			"updated_at":   schema.StringAttribute{Computed: true},
		},
	}
}

func (r *connectionResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *connectionResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan, cfg connectionModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body, ok := buildBody(plan, cfg, resp.Diagnostics.AddAttributeError)
	if !ok {
		return
	}
	if plan.RestoreArch.ValueBool() {
		archivedID, err := r.findArchived(ctx, plan.Name.ValueString())
		if err != nil {
			resp.Diagnostics.AddError("Look up archived connections failed", err.Error())
			return
		}
		if archivedID != "" {
			body["restore"] = true
			id := client.EscapeID(archivedID)
			if err := r.c.Do(ctx, "PUT", "/v2/connections/"+id, body, nil); err != nil {
				resp.Diagnostics.AddError("Restore archived connection failed", err.Error()+"\n\nSet restore_archived = false to create a new connection instead.")
				return
			}
			resp.Diagnostics.AddWarning("Restored archived connection",
				"Restored archived connection "+archivedID+" named "+plan.Name.ValueString()+" instead of creating a new one, keeping its ID and grants. Set restore_archived = false to create a new connection instead.")
			if r.reread(ctx, id, &plan, &resp.Diagnostics) {
				resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
			}
			return
		}
	}
	var got connection
	if err := r.c.Do(ctx, "POST", "/v2/connections", body, &got); err != nil {
		resp.Diagnostics.AddError("Create connection failed", err.Error())
		return
	}
	connToState(&got, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// findArchived returns the most recently updated archived connection named name, or "".
func (r *connectionResource) findArchived(ctx context.Context, name string) (string, error) {
	all, err := client.ListAllPaged[connection](ctx, r.c, "/v2/connections", url.Values{"includeArchived": {"true"}})
	if err != nil {
		return "", err
	}
	return pickArchived(all, name), nil
}

// pickArchived chooses the most recently updated archived connection with this name.
func pickArchived(all []connection, name string) string {
	var best *connection
	for i := range all {
		c := &all[i]
		if c.IsArchived && c.Name == name && (best == nil || c.UpdatedAt.After(best.UpdatedAt)) {
			best = c
		}
	}
	if best == nil {
		return ""
	}
	return best.ConnectionID
}

// connectionGone reports a deleted (404) or archived (409 connection_archived) connection.
func connectionGone(err error) (gone, archived bool) {
	switch {
	case client.IsNotFound(err):
		return true, false
	case client.IsArchived(err):
		return true, true
	}
	return false, false
}

func (r *connectionResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state connectionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var got connection
	err := r.c.Do(ctx, "GET", "/v2/connections/"+client.EscapeID(state.ID.ValueString()), nil, &got)
	if gone, archived := connectionGone(err); gone {
		if archived {
			resp.Diagnostics.AddWarning("Connection archived",
				"Connection "+state.ID.ValueString()+" is archived in Sigma. Removing it from state; the next apply restores it unless restore_archived = false.")
		}
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Read connection failed", err.Error())
		return
	}
	connToState(&got, &state)
	if state.RestoreArch.IsNull() {
		state.RestoreArch = types.BoolValue(true) // import: take the default
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *connectionResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state, cfg connectionModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := client.EscapeID(state.ID.ValueString())
	if !needsPut(plan, state) {
		// Name-only change: PATCH takes just the name, so credentials are never re-sent.
		if !plan.Name.Equal(state.Name) {
			if err := r.c.Do(ctx, "PATCH", "/v2/connections/"+id, map[string]any{"name": plan.Name.ValueString()}, nil); err != nil {
				resp.Diagnostics.AddError("Rename connection failed", err.Error())
				return
			}
		}
		if r.reread(ctx, id, &plan, &resp.Diagnostics) {
			resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		}
		return
	}
	if staleDetails(plan.DetailsJSON, cfg.DetailsJSON) {
		resp.Diagnostics.AddAttributeError(path.Root("details_json"), "details_json is in ignore_changes",
			"Changing a setting needs Sigma's connection update (PUT), which replaces the connection details, so it would re-send the old details_json from state "+
				"instead of your configuration. Renames work under ignore_changes; for this change, remove details_json from ignore_changes or make it outside Terraform.")
		return
	}
	if plan.DetailsJSON.IsNull() || plan.DetailsJSON.IsUnknown() || plan.DetailsJSON.ValueString() == "" {
		resp.Diagnostics.AddAttributeError(path.Root("details_json"), "details_json required to update",
			"Changing a setting needs Sigma's connection update (PUT), which replaces the connection details, so details_json must be set. "+
				"If you added ignore_changes = [details_json] after an import, remove it and apply once, or make this change outside Terraform.")
		return
	}
	body, ok := buildBody(plan, cfg, resp.Diagnostics.AddAttributeError)
	if !ok {
		return
	}
	if err := r.c.Do(ctx, "PUT", "/v2/connections/"+id, body, nil); err != nil {
		resp.Diagnostics.AddError("Update connection failed", err.Error())
		return
	}
	if r.reread(ctx, id, &plan, &resp.Diagnostics) {
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	}
}

// reread refreshes dst from GET after an update; on failure the prior state is kept.
func (r *connectionResource) reread(ctx context.Context, id string, dst *connectionModel, diags *diag.Diagnostics) bool {
	var got connection
	if err := r.c.Do(ctx, "GET", "/v2/connections/"+id, nil, &got); err != nil {
		diags.AddError("Re-read after update failed", err.Error())
		return false
	}
	connToState(&got, dst)
	return true
}

// needsPut reports whether the update changes details_json or a setting, which only PUT can apply.
func needsPut(plan, state connectionModel) bool {
	if plan.DetailsJSON.IsUnknown() || !plan.DetailsJSON.Equal(state.DetailsJSON) {
		return true
	}
	changed := func(p, s attr.Value) bool { return !p.IsUnknown() && !p.IsNull() && !p.Equal(s) }
	return changed(plan.SchedulePool, state.SchedulePool) || changed(plan.CatalogPool, state.CatalogPool) ||
		changed(plan.ResultPool, state.ResultPool) || changed(plan.TimeoutSecs, state.TimeoutSecs) ||
		changed(plan.FriendlyNames, state.FriendlyNames)
}

func (r *connectionResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state connectionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.c.Do(ctx, "DELETE", "/v2/connections/"+client.EscapeID(state.ID.ValueString()), nil, nil); err != nil && !client.IsNotFound(err) && !client.IsArchived(err) {
		resp.Diagnostics.AddError("Delete connection failed", err.Error())
	}
}

func (r *connectionResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func connToState(c *connection, dst *connectionModel) {
	dst.ID = types.StringValue(c.ConnectionID)
	dst.OrganizationID = types.StringValue(c.OrganizationID)
	dst.Name = types.StringValue(c.Name)
	dst.Type = types.StringValue(c.Type)
	dst.UseOauth = types.BoolValue(c.UseOauth)
	dst.OauthClientID = types.StringValue(c.OauthClientID)
	dst.OauthJwkSetID = types.StringValue(c.OauthJwkSetID)
	dst.RoleSwitching = types.StringValue(c.RoleSwitching)
	dst.IsSample = types.BoolValue(c.IsSample)
	dst.IsAuditLog = types.BoolValue(c.IsAuditLog)
	var pool poolSizes
	if c.PoolSizes != nil {
		pool = *c.PoolSizes
	}
	dst.SchedulePool = intOr(pool.SchedulePoolSize, dst.SchedulePool)
	dst.CatalogPool = intOr(pool.CatalogPoolSize, dst.CatalogPool)
	dst.ResultPool = intOr(pool.ResultPoolSize, dst.ResultPool)
	var timeout *float64
	if c.Timeout != nil {
		timeout = c.Timeout.Default
	}
	dst.TimeoutSecs = intOr(timeout, dst.TimeoutSecs)
	switch {
	case c.FriendlyName != nil:
		dst.FriendlyNames = types.BoolValue(*c.FriendlyName)
	case dst.FriendlyNames.IsUnknown():
		dst.FriendlyNames = types.BoolNull()
	}
	dst.CreatedAt = types.StringValue(c.CreatedAt.Format("2006-01-02T15:04:05Z07:00"))
	dst.UpdatedAt = types.StringValue(c.UpdatedAt.Format("2006-01-02T15:04:05Z07:00"))
	// Note: details_json is not refreshed from the API (credentials aren't returned).
	// State retains the user's last-applied JSON. Drift in non-credential fields is
	// undetected by design; users can change them and re-apply.
}

// buildBody assembles the POST/PUT body. Pool sizes come from config only (sending any marks the pool as custom);
// timeout and friendly names come from the plan because PUT resets them when omitted.
func buildBody(plan, cfg connectionModel, addErr func(path.Path, string, string)) (map[string]any, bool) {
	var details any
	if err := json.Unmarshal([]byte(plan.DetailsJSON.ValueString()), &details); err != nil {
		addErr(path.Root("details_json"), "Invalid JSON", err.Error())
		return nil, false
	}
	body := map[string]any{
		"name":    plan.Name.ValueString(),
		"details": details,
	}
	pool := map[string]any{}
	for _, f := range []struct {
		key, attr string
		v         types.Int64
	}{
		{"schedulePoolSize", "schedule_pool_size", cfg.SchedulePool},
		{"catalogPoolSize", "catalog_pool_size", cfg.CatalogPool},
		{"resultPoolSize", "result_pool_size", cfg.ResultPool},
	} {
		if f.v.IsNull() || f.v.IsUnknown() {
			continue
		}
		if f.v.ValueInt64() < 1 {
			addErr(path.Root(f.attr), "Invalid pool size", "Must be at least 1.")
			return nil, false
		}
		pool[f.key] = f.v.ValueInt64()
	}
	if len(pool) > 0 {
		body["poolSizes"] = pool
	}
	if !plan.TimeoutSecs.IsNull() && !plan.TimeoutSecs.IsUnknown() {
		if plan.TimeoutSecs.ValueInt64() < 1 {
			addErr(path.Root("timeout_secs"), "Invalid timeout", "Must be at least 1 second.")
			return nil, false
		}
		body["timeoutSecs"] = plan.TimeoutSecs.ValueInt64()
	}
	if !plan.FriendlyNames.IsNull() && !plan.FriendlyNames.IsUnknown() {
		body["useFriendlyNames"] = plan.FriendlyNames.ValueBool()
	}
	return body, true
}

// staleDetails reports a known config details_json that the plan doesn't carry (ignore_changes).
func staleDetails(plan, cfg types.String) bool {
	return !cfg.IsNull() && !cfg.IsUnknown() && !plan.IsUnknown() && plan.ValueString() != cfg.ValueString()
}

// intOr uses the server value when present, else keeps a known prior value (null if unknown).
func intOr(server *float64, prior types.Int64) types.Int64 {
	if server != nil {
		return types.Int64Value(int64(*server))
	}
	if prior.IsUnknown() {
		return types.Int64Null()
	}
	return prior
}
