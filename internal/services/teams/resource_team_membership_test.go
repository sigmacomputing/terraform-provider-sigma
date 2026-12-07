package teams_test

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"

	"github.com/sigmacomputing/terraform-provider-sigma/internal/acctest"
)

// TestAccTeamMembership_basic covers add, granting and revoking team admin in
// place, and import.
func TestAccTeamMembership_basic(t *testing.T) {
	teamName := acctest.AccRandName("team")
	email := acctest.AccRandName("member") + "@example.invalid"
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccTeamMembershipConfig(teamName, email, ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("sigma_team_membership.test", "is_team_admin", "false"),
					resource.TestCheckResourceAttrPair("sigma_team_membership.test", "team_id", "sigma_team.parent", "id"),
					resource.TestCheckResourceAttrPair("sigma_team_membership.test", "member_id", "sigma_member.parent", "id"),
					resource.TestCheckResourceAttrSet("sigma_team_membership.test", "id"),
				),
			},
			{
				Config: testAccTeamMembershipConfig(teamName, email, "is_team_admin = true"),
				Check:  resource.TestCheckResourceAttr("sigma_team_membership.test", "is_team_admin", "true"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("sigma_team_membership.test", plancheck.ResourceActionUpdate)},
				},
			},
			{
				ResourceName:      "sigma_team_membership.test",
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: testAccTeamMembershipConfig(teamName, email, "is_team_admin = false"),
				Check:  resource.TestCheckResourceAttr("sigma_team_membership.test", "is_team_admin", "false"),
			},
			{
				ResourceName:      "sigma_team_membership.test",
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

// TestAccTeamMembership_createAdmin covers granting team admin at create time.
func TestAccTeamMembership_createAdmin(t *testing.T) {
	teamName := acctest.AccRandName("team")
	email := acctest.AccRandName("member") + "@example.invalid"
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccTeamMembershipConfig(teamName, email, "is_team_admin = true"),
				Check:  resource.TestCheckResourceAttr("sigma_team_membership.test", "is_team_admin", "true"),
			},
			{
				// Removing the attribute leaves admin status alone.
				Config: testAccTeamMembershipConfig(teamName, email, ""),
				Check:  resource.TestCheckResourceAttr("sigma_team_membership.test", "is_team_admin", "true"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}

func testAccTeamMembershipConfig(teamName, email, extra string) string {
	return fmt.Sprintf(`
resource "sigma_team" "parent" {
  name       = %q
  visibility = "private"
}

resource "sigma_member" "parent" {
  email       = %q
  first_name  = "AccTest"
  last_name   = "TeamMember"
  member_type = "view"
}

resource "sigma_team_membership" "test" {
  team_id   = sigma_team.parent.id
  member_id = sigma_member.parent.id
  %s
}
`, teamName, email, extra)
}
