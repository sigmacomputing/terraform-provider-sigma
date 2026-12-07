package user_attributes_test

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"

	"github.com/sigmacomputing/terraform-provider-sigma/internal/acctest"
)

// TestAccUserAttribute_basic covers create, in-place update (rename, new
// description, changed then cleared default) and import.
func TestAccUserAttribute_basic(t *testing.T) {
	name := acctest.AccRandName("ua")
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccUserAttributeConfig(name, "v0 acctest", `"global"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("sigma_user_attribute.test", "name", name),
					resource.TestCheckResourceAttr("sigma_user_attribute.test", "default_value", "global"),
					resource.TestCheckResourceAttrSet("sigma_user_attribute.test", "id"),
				),
			},
			{
				Config: testAccUserAttributeConfig(name+"_renamed", "v1 acctest", `"regional"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("sigma_user_attribute.test", "name", name+"_renamed"),
					resource.TestCheckResourceAttr("sigma_user_attribute.test", "description", "v1 acctest"),
					resource.TestCheckResourceAttr("sigma_user_attribute.test", "default_value", "regional"),
				),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("sigma_user_attribute.test", plancheck.ResourceActionUpdate)},
				},
			},
			{
				Config: testAccUserAttributeConfig(name+"_renamed", "v1 acctest", "null"),
				Check:  resource.TestCheckNoResourceAttr("sigma_user_attribute.test", "default_value"),
			},
			{
				// Removing description clears it in place.
				Config: fmt.Sprintf("resource \"sigma_user_attribute\" \"test\" {\n  name = %q\n}\n", name+"_renamed"),
				Check:  resource.TestCheckResourceAttr("sigma_user_attribute.test", "description", ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("sigma_user_attribute.test", plancheck.ResourceActionUpdate)},
				},
			},
			{
				ResourceName:      "sigma_user_attribute.test",
				ImportState:       true,
				ImportStateVerify: true,
				// default_value is Sensitive but stored in state; import retrieves it.
				// However the API's GET response shape may not always echo it back —
				// so ignore on verify if it differs.
				ImportStateVerifyIgnore: []string{"default_value"},
			},
		},
	})
}

func testAccUserAttributeConfig(name, description, defaultValue string) string {
	return fmt.Sprintf(`
resource "sigma_user_attribute" "test" {
  name          = %q
  description   = %q
  default_value = %s
}
`, name, description, defaultValue)
}
