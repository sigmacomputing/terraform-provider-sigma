package orgsettings

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/sigmacomputing/terraform-provider-sigma/internal/client"
)

var (
	_ resource.Resource                   = (*aiBudgetAssignmentResource)(nil)
	_ resource.ResourceWithConfigure      = (*aiBudgetAssignmentResource)(nil)
	_ resource.ResourceWithImportState    = (*aiBudgetAssignmentResource)(nil)
	_ resource.ResourceWithValidateConfig = (*aiBudgetAssignmentResource)(nil)
)

const (
	aiBudgetAssignmentsPath = "/v2/organizations/settings/aiBudgets/assignments"
	maxMonthlyBudgetCents   = 1844674407370
)

func NewAIBudgetAssignmentResource() resource.Resource { return &aiBudgetAssignmentResource{} }

type aiBudgetAssignmentResource struct{ c *client.Client }

type aiBudgetAssignmentModel struct {
	ID                 types.String `tfsdk:"id"`
	MemberID           types.String `tfsdk:"member_id"`
	TeamID             types.String `tfsdk:"team_id"`
	AccountTypeID      types.String `tfsdk:"account_type_id"`
	MonthlyBudgetCents types.Int64  `tfsdk:"monthly_budget_cents"`
	TeamPosition       types.String `tfsdk:"team_position"`
	TeamPrecedence     types.String `tfsdk:"team_precedence"`
	CreatedAt          types.String `tfsdk:"created_at"`
	UpdatedAt          types.String `tfsdk:"updated_at"`
}

type aiBudgetPosition struct {
	Type string `json:"type"`
}

type aiBudgetAssignee struct {
	Type          string            `json:"type"`
	MemberID      string            `json:"memberId,omitempty"`
	TeamID        string            `json:"teamId,omitempty"`
	AccountTypeID string            `json:"accountTypeId,omitempty"`
	Position      *aiBudgetPosition `json:"position,omitempty"`
	Precedence    string            `json:"precedence,omitempty"`
}

type aiBudgetAssignmentReq struct {
	Assignee           aiBudgetAssignee `json:"assignee"`
	MonthlyBudgetCents int64            `json:"monthlyBudgetCents"`
}

type aiBudgetAssignment struct {
	AssignmentID       string           `json:"assignmentId"`
	Assignee           aiBudgetAssignee `json:"assignee"`
	MonthlyBudgetCents int64            `json:"monthlyBudgetCents"`
	CreatedAt          string           `json:"createdAt"`
	UpdatedAt          string           `json:"updatedAt"`
}

func (r *aiBudgetAssignmentResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ai_budget_assignment"
}

func (r *aiBudgetAssignmentResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	computed := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		Description: "Monthly AI budget assigned to a member, team or account type. Set exactly one of `member_id`, `team_id` or `account_type_id`. " +
			"A member's budget comes from the most specific assignment: member, then team (highest precedence wins), then account type, then the organization default. " +
			"Sigma keeps one assignment per assignee, so creating this resource replaces any budget the assignee already has; declare each assignee once, since two resources for the same assignee share one assignment and destroying either removes it. " +
			"Sigma enforces a tight hourly quota on this API, so the provider lists assignments once per run; a 429 can block further calls for up to an hour. Import by assignment ID.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: computed, Description: "Budget assignment ID."},
			"member_id": schema.StringAttribute{Optional: true, PlanModifiers: replace,
				Description: "Member (user) ID to assign the budget to."},
			"team_id": schema.StringAttribute{Optional: true, PlanModifiers: replace,
				Description: "Team ID whose members get the budget."},
			"account_type_id": schema.StringAttribute{Optional: true, PlanModifiers: replace,
				Description: "Account type ID whose users get the budget."},
			"monthly_budget_cents": schema.Int64Attribute{Required: true,
				Description: "Monthly AI spend limit per person, in US cents (2550 = $25.50). From 1 to 1844674407370."},
			"team_position": schema.StringAttribute{Optional: true, PlanModifiers: replace,
				Description: "Team assignments only: `first` (highest precedence) or `last` (lowest). Sent only at creation and not read back; reorder teams in Sigma afterwards."},
			"team_precedence": schema.StringAttribute{Computed: true,
				Description: "Team precedence key; higher keys (case-sensitive, descending lexicographic order) take precedence."},
			"created_at": schema.StringAttribute{Computed: true, PlanModifiers: computed},
			"updated_at": schema.StringAttribute{Computed: true},
		},
	}
}

func (r *aiBudgetAssignmentResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m aiBudgetAssignmentModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	set, unknown := 0, false
	for _, v := range []types.String{m.MemberID, m.TeamID, m.AccountTypeID} {
		if v.IsUnknown() {
			unknown = true
		} else if !v.IsNull() {
			set++
		}
	}
	if !unknown && set != 1 {
		resp.Diagnostics.AddAttributeError(path.Root("member_id"), "Invalid assignee",
			"Set exactly one of member_id, team_id or account_type_id.")
	}
	if !m.TeamPosition.IsNull() && !m.TeamPosition.IsUnknown() {
		if p := m.TeamPosition.ValueString(); p != "first" && p != "last" {
			resp.Diagnostics.AddAttributeError(path.Root("team_position"), "Invalid team_position",
				fmt.Sprintf("Must be `first` or `last`, got %q.", p))
		}
		if !m.TeamID.IsUnknown() && m.TeamID.IsNull() {
			resp.Diagnostics.AddAttributeError(path.Root("team_position"), "Invalid team_position",
				"team_position only applies to team assignments (team_id).")
		}
	}
	if c := m.MonthlyBudgetCents; !c.IsNull() && !c.IsUnknown() && (c.ValueInt64() < 1 || c.ValueInt64() > maxMonthlyBudgetCents) {
		resp.Diagnostics.AddAttributeError(path.Root("monthly_budget_cents"), "Invalid monthly_budget_cents",
			fmt.Sprintf("Must be from 1 to %d.", int64(maxMonthlyBudgetCents)))
	}
}

func (r *aiBudgetAssignmentResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

// assigneeFor builds the request assignee from the model; position is sent only when asked.
func assigneeFor(m aiBudgetAssignmentModel, withPosition bool) aiBudgetAssignee {
	switch {
	case !m.MemberID.IsNull():
		return aiBudgetAssignee{Type: "member", MemberID: m.MemberID.ValueString()}
	case !m.TeamID.IsNull():
		a := aiBudgetAssignee{Type: "team", TeamID: m.TeamID.ValueString()}
		if withPosition && !m.TeamPosition.IsNull() {
			a.Position = &aiBudgetPosition{Type: m.TeamPosition.ValueString()}
		}
		return a
	default:
		return aiBudgetAssignee{Type: "account-type", AccountTypeID: m.AccountTypeID.ValueString()}
	}
}

// listAssignments lists every assignment once per provider run; the endpoint has a tight hourly quota.
func (r *aiBudgetAssignmentResource) listAssignments(ctx context.Context) ([]aiBudgetAssignment, error) {
	return client.CachedList(r.c, aiBudgetAssignmentsPath, func() ([]aiBudgetAssignment, error) {
		return client.ListAllPageToken[aiBudgetAssignment](ctx, r.c, aiBudgetAssignmentsPath, client.PageSize(client.MaxPageSize))
	})
}

func applyAssignment(m *aiBudgetAssignmentModel, a aiBudgetAssignment) {
	m.ID = types.StringValue(a.AssignmentID)
	m.MonthlyBudgetCents = types.Int64Value(a.MonthlyBudgetCents)
	m.CreatedAt = types.StringValue(a.CreatedAt)
	m.UpdatedAt = types.StringValue(a.UpdatedAt)
	m.MemberID, m.TeamID, m.AccountTypeID = types.StringNull(), types.StringNull(), types.StringNull()
	m.TeamPrecedence = types.StringNull()
	switch a.Assignee.Type {
	case "member":
		m.MemberID = types.StringValue(a.Assignee.MemberID)
	case "team":
		m.TeamID = types.StringValue(a.Assignee.TeamID)
		m.TeamPrecedence = types.StringValue(a.Assignee.Precedence)
	case "account-type":
		m.AccountTypeID = types.StringValue(a.Assignee.AccountTypeID)
	}
}

func (r *aiBudgetAssignmentResource) upsert(ctx context.Context, m *aiBudgetAssignmentModel, withPosition bool) error {
	defer client.InvalidateList(r.c, aiBudgetAssignmentsPath)
	body := aiBudgetAssignmentReq{Assignee: assigneeFor(*m, withPosition), MonthlyBudgetCents: m.MonthlyBudgetCents.ValueInt64()}
	var out aiBudgetAssignment
	if err := r.c.Do(ctx, "POST", aiBudgetAssignmentsPath, body, &out); err != nil {
		return err
	}
	applyAssignment(m, out)
	return nil
}

func (r *aiBudgetAssignmentResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan aiBudgetAssignmentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.upsert(ctx, &plan, true); err != nil {
		resp.Diagnostics.AddError("Assign AI budget failed", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *aiBudgetAssignmentResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state aiBudgetAssignmentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	all, err := r.listAssignments(ctx)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("List AI budget assignments failed", err.Error())
		return
	}
	for _, a := range all {
		if a.AssignmentID == state.ID.ValueString() {
			applyAssignment(&state, a)
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			return
		}
	}
	resp.State.RemoveResource(ctx)
}

func (r *aiBudgetAssignmentResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan aiBudgetAssignmentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.upsert(ctx, &plan, false); err != nil {
		resp.Diagnostics.AddError("Update AI budget failed", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *aiBudgetAssignmentResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state aiBudgetAssignmentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	defer client.InvalidateList(r.c, aiBudgetAssignmentsPath)
	err := r.c.Do(ctx, "DELETE", aiBudgetAssignmentsPath+"/"+client.EscapeID(state.ID.ValueString()), nil, nil)
	if err != nil && !client.IsNotFound(err) {
		resp.Diagnostics.AddError("Delete AI budget assignment failed", err.Error())
	}
}

func (r *aiBudgetAssignmentResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
