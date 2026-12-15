package provider_test

import (
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/sigmacomputing/terraform-provider-sigma/internal/acctest"
)

// Bad tenant settings must fail Configure before any API call (the base URL is unroutable).
func TestProviderConfigure_TenantValidation(t *testing.T) {
	const creds = `
  base_url      = "https://127.0.0.1:1"
  client_id     = "id"
  client_secret = "secret"`
	cases := map[string]struct {
		cfg string
		err string
	}{
		"empty tenant_id": {
			cfg: `provider "sigma" {` + creds + `
  tenant_id = ""
}`,
			err: `tenant_id is empty`,
		},
		"malformed tenant_id": {
			cfg: `provider "sigma" {` + creds + `
  tenant_id = "not-a-uuid"
}`,
			err: `Invalid tenant_id`,
		},
		"tenant_base_url without tenant_id": {
			cfg: `provider "sigma" {` + creds + `
  tenant_base_url = "https://aws-api.sigmacomputing.com"
}`,
			err: `tenant_base_url requires tenant_id`,
		},
		"unknown tenant_id": {
			cfg: `provider "sigma" {` + creds + `
  tenant_id = terraform_data.later.output
}
resource "terraform_data" "later" {
  input = "00000000-0000-0000-0000-000000000000"
}`,
			err: `tenant_id must be known at plan time`,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Setenv("SIGMA_TENANT_ID", "")
			t.Setenv("SIGMA_TENANT_BASE_URL", "")
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
				Steps: []resource.TestStep{{
					Config:      tc.cfg + "\ndata \"sigma_members\" \"x\" {}\n",
					ExpectError: regexp.MustCompile(tc.err),
				}},
			})
		})
	}
}
