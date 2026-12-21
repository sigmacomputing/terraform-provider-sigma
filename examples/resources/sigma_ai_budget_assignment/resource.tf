# $20/month per person for everyone on the Analyst account type.
resource "sigma_ai_budget_assignment" "analysts" {
  account_type_id      = sigma_account_type.analyst.id
  monthly_budget_cents = 2000
}

# $50/month for the data team, ahead of other team assignments.
resource "sigma_ai_budget_assignment" "data_team" {
  team_id              = sigma_team.data.id
  monthly_budget_cents = 5000
  team_position        = "first"
}
