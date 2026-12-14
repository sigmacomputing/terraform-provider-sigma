package connections_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/sigmacomputing/terraform-provider-sigma/internal/acctest"
	"github.com/sigmacomputing/terraform-provider-sigma/internal/client"
)

// A connection archived in Sigma (409 connection_archived) and its grants are
// dropped from state, and the next apply recreates them under the same name.
func TestAccConnection_archivedOutOfBand(t *testing.T) {
	account, user, privateKey := snowflakeEnv(t)
	cfg := testAccConnectionGrantConfig(acctest.AccRandName("conn-arch"), acctest.AccRandName("team"), account, user, privateKey)
	var firstID string
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: cfg,
				Check: resource.ComposeAggregateTestCheckFunc(
					func(s *terraform.State) error {
						firstID = s.RootModule().Resources["sigma_connection.parent"].Primary.ID
						return acctest.NewClient(t).Do(context.Background(), "DELETE", "/v2/connections/"+client.EscapeID(firstID), nil, nil)
					},
				),
				// Refresh must drop the archived connection and grant, not error.
				ExpectNonEmptyPlan: true,
			},
			{
				Config: cfg,
				Check: resource.ComposeAggregateTestCheckFunc(
					func(s *terraform.State) error {
						if id := s.RootModule().Resources["sigma_connection.parent"].Primary.ID; id == firstID {
							return fmt.Errorf("connection not recreated: still %s", id)
						}
						return nil
					},
					resource.TestCheckResourceAttrPair("sigma_connection_grant.test", "connection_id", "sigma_connection.parent", "id"),
				),
			},
		},
	})
}
