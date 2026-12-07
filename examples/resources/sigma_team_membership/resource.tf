resource "sigma_team_membership" "alice_in_analytics" {
  team_id   = sigma_team.analytics.id
  member_id = sigma_member.alice.id
}

# Grant team admin; set to false to revoke (removing the line leaves it as is).
resource "sigma_team_membership" "bob_admins_analytics" {
  team_id       = sigma_team.analytics.id
  member_id     = sigma_member.bob.id
  is_team_admin = true
}
