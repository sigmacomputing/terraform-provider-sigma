package tenants_test

import (
	"fmt"
	"strconv"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/sigmacomputing/terraform-provider-sigma/internal/acctest"
)

// Needs an org with at least one tenant; lists without creating any.
func TestAccTenantsDataSource_basic(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `data "sigma_tenants" "all" {}`,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrSet("data.sigma_tenants.all", "tenants.0.id"),
					resource.TestCheckResourceAttrSet("data.sigma_tenants.all", "tenants.0.slug"),
					resource.TestCheckResourceAttrSet("data.sigma_tenants.all", "tenants.0.tenant_api_url"),
				),
			},
			{
				Config: `
data "sigma_tenants" "all" {}

data "sigma_tenants" "one" {
  search = data.sigma_tenants.all.tenants[0].slug
}
`,
				Check: searchFindsSlug,
			},
		},
	})
}

// searchFindsSlug checks that searching by the first tenant's slug returns it.
func searchFindsSlug(s *terraform.State) error {
	all := s.RootModule().Resources["data.sigma_tenants.all"].Primary.Attributes
	one := s.RootModule().Resources["data.sigma_tenants.one"].Primary.Attributes
	want := all["tenants.0.slug"]
	n, _ := strconv.Atoi(one["tenants.#"])
	for i := 0; i < n; i++ {
		if one[fmt.Sprintf("tenants.%d.slug", i)] == want {
			return nil
		}
	}
	return fmt.Errorf("search %q returned %d tenants, none with that slug", want, n)
}
