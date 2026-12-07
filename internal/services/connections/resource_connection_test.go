package connections_test

import (
	"context"
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/sigmacomputing/terraform-provider-sigma/internal/acctest"
)

// TestAccConnection_basic exercises a real Snowflake connection end-to-end.
// Gated on SIGMA_TEST_SNOWFLAKE_* env vars — Sigma validates connectivity at
// create time, so we need live credentials. details_json is write-only
// (Sigma's GET strips credentials), so it's ignored on import verify.
func TestAccConnection_basic(t *testing.T) {
	account, user, privateKey := snowflakeEnv(t)
	name := acctest.AccRandName("conn")
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccConnectionConfig(name, account, user, privateKey, ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("sigma_connection.test", "name", name),
					resource.TestCheckResourceAttr("sigma_connection.test", "type", "snowflake"),
					resource.TestCheckResourceAttrSet("sigma_connection.test", "id"),
					// oauth_client_id is a Computed field (added in v0.1.1). A key-pair
					// Snowflake connection doesn't use OAuth, so it must round-trip as a
					// known empty string — this locks the field into state handling.
					resource.TestCheckResourceAttr("sigma_connection.test", "oauth_client_id", ""),
				),
			},
			{
				// A rename alone must not mark the pool as custom-configured.
				Config: testAccConnectionConfig(name+"-r1", account, user, privateKey, ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("sigma_connection.test", "name", name+"-r1"),
					testAccCheckPoolConfigured(t, false),
				),
			},
			{
				// Rename + settings go through PUT, which re-sends details_json.
				Config: testAccConnectionConfig(name+"-renamed", account, user, privateKey, `
  timeout_secs       = 600
  use_friendly_names = false
  schedule_pool_size = 5`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("sigma_connection.test", "name", name+"-renamed"),
					resource.TestCheckResourceAttr("sigma_connection.test", "timeout_secs", "600"),
					resource.TestCheckResourceAttr("sigma_connection.test", "use_friendly_names", "false"),
					resource.TestCheckResourceAttr("sigma_connection.test", "schedule_pool_size", "5"),
					testAccCheckPoolConfigured(t, true),
				),
			},
			{
				ResourceName:            "sigma_connection.test",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"details_json"}, // write-only
			},
			{
				// Under ignore_changes a rename goes through PATCH; the changed details must not be sent.
				Config: testAccConnectionIgnoredConfig(name+"-r2", account, user, privateKey, ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("sigma_connection.test", "name", name+"-r2"),
					testAccCheckWarehouseNot(t, "TF_ACC_NOT_SENT"),
					testAccCheckPoolConfigured(t, true),
				),
			},
			{
				// A setting change needs PUT, which would re-send stale details: it must fail.
				Config:      testAccConnectionIgnoredConfig(name+"-r2", account, user, privateKey, "\n  timeout_secs = 300"),
				ExpectError: regexp.MustCompile(`details_json is in ignore_changes`),
			},
		},
	})
}

func testAccConnectionIgnoredConfig(name, account, user, privateKey, extra string) string {
	return fmt.Sprintf(`
resource "sigma_connection" "test" {
  name = %q%s
  details_json = jsonencode({
    type       = "snowflake"
    authType   = "key-pair"
    account    = %q
    user       = %q
    privateKey = %q
    warehouse  = "TF_ACC_NOT_SENT"
  })
  lifecycle {
    ignore_changes = [details_json]
  }
}
`, name, extra, account, user, privateKey)
}

// testAccCheckWarehouseNot asserts Sigma's stored details don't carry the given warehouse.
func testAccCheckWarehouseNot(t *testing.T, warehouse string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		id := s.RootModule().Resources["sigma_connection.test"].Primary.ID
		var got struct {
			Details map[string]any `json:"details"`
		}
		if err := acctest.NewClient(t).Do(context.Background(), "GET", "/v2/connections/"+id, nil, &got); err != nil {
			return err
		}
		if got.Details["warehouse"] == warehouse {
			return fmt.Errorf("details were re-sent: warehouse = %v", got.Details["warehouse"])
		}
		return nil
	}
}

func testAccConnectionConfig(name, account, user, privateKey, extra string) string {
	return fmt.Sprintf(`
resource "sigma_connection" "test" {
  name = %q%s
  details_json = jsonencode({
    type       = "snowflake"
    authType   = "key-pair"
    account    = %q
    user       = %q
    privateKey = %q
  })
}
`, name, extra, account, user, privateKey)
}

// testAccCheckPoolConfigured asserts Sigma's isPoolConfigured flag, which the schema doesn't expose.
func testAccCheckPoolConfigured(t *testing.T, want bool) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		id := s.RootModule().Resources["sigma_connection.test"].Primary.ID
		var got struct {
			PoolSizes struct {
				IsPoolConfigured bool `json:"isPoolConfigured"`
			} `json:"poolSizes"`
		}
		if err := acctest.NewClient(t).Do(context.Background(), "GET", "/v2/connections/"+id, nil, &got); err != nil {
			return err
		}
		if got.PoolSizes.IsPoolConfigured != want {
			return fmt.Errorf("isPoolConfigured = %v, want %v", got.PoolSizes.IsPoolConfigured, want)
		}
		return nil
	}
}
