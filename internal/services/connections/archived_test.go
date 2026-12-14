package connections_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/sigmacomputing/terraform-provider-sigma/internal/acctest"
	"github.com/sigmacomputing/terraform-provider-sigma/internal/client"
)

// A connection archived in Sigma (409 connection_archived) and its grants are
// dropped from state. The next apply restores it (same ID, grants kept), or
// with restore_archived = false creates a new one.
func TestAccConnection_archivedOutOfBand(t *testing.T) {
	account, user, privateKey := snowflakeEnv(t)
	cfg := testAccConnectionGrantConfig(acctest.AccRandName("conn-arch"), acctest.AccRandName("team"), account, user, privateKey)
	noRestore := strings.Replace(cfg, "resource \"sigma_connection\" \"parent\" {\n", "resource \"sigma_connection\" \"parent\" {\n  restore_archived = false\n", 1)
	var firstID string
	connID := func(s *terraform.State) string { return s.RootModule().Resources["sigma_connection.parent"].Primary.ID }
	archive := func(s *terraform.State) error {
		return acctest.NewClient(t).Do(context.Background(), "DELETE", "/v2/connections/"+client.EscapeID(connID(s)), nil, nil)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: cfg,
				Check: func(s *terraform.State) error {
					firstID = connID(s)
					return archive(s)
				},
				// Refresh must drop the archived connection and grant, not error.
				ExpectNonEmptyPlan: true,
			},
			{
				Config: cfg,
				Check: resource.ComposeAggregateTestCheckFunc(
					func(s *terraform.State) error {
						if id := connID(s); id != firstID {
							return fmt.Errorf("connection not restored: got %s, want %s", id, firstID)
						}
						return nil
					},
					resource.TestCheckResourceAttr("sigma_connection.parent", "restore_archived", "true"),
					resource.TestCheckResourceAttrPair("sigma_connection_grant.test", "connection_id", "sigma_connection.parent", "id"),
				),
			},
			{
				Config:             noRestore,
				Check:              archive,
				ExpectNonEmptyPlan: true,
			},
			{
				Config: noRestore,
				Check: resource.ComposeAggregateTestCheckFunc(
					func(s *terraform.State) error {
						if id := connID(s); id == firstID {
							return fmt.Errorf("restore_archived = false restored %s instead of creating", id)
						}
						return nil
					},
					resource.TestCheckResourceAttrPair("sigma_connection_grant.test", "connection_id", "sigma_connection.parent", "id"),
				),
			},
		},
	})
}
