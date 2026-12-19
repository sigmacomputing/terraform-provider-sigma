---
page_title: "Sigma Provider"
description: |-
    Manage a Sigma organization as code: members, teams and account types, warehouse connections and grants, workspaces and folders, user attributes, tenants, organization settings, and more.
---

# Sigma Provider

Manage a Sigma organization as code: members, teams and account types, warehouse connections and grants, workspaces and folders, user attributes, tenants, organization settings, and more.

Use the Sigma provider to manage identity and access, warehouse connections and grants, workspaces and content, organization settings, and tenants as code. The provider calls Sigma's [REST API](https://help.sigmacomputing.com/reference). For setup steps in the Sigma documentation, see [Get started with the Sigma Terraform provider](https://help.sigmacomputing.com/docs/terraform-provider).

~> **Pre-1.0 provider.** Resources and attributes can change between minor versions. Pin a minor version (`~> 0.18`) and read the [changelog](https://github.com/sigmacomputing/terraform-provider-sigma/blob/main/CHANGELOG.md) before you upgrade.

## Example usage

```terraform
terraform {
  required_providers {
    sigma = {
      source  = "sigmacomputing/sigma"
      version = "~> 0.18"
    }
  }
}

# All three attributes can be set via env vars instead:
#   SIGMA_BASE_URL, SIGMA_CLIENT_ID, SIGMA_CLIENT_SECRET
provider "sigma" {
  base_url      = "https://api.sigmacomputing.com"
  client_id     = var.sigma_client_id
  client_secret = var.sigma_client_secret
}

variable "sigma_client_id" {
  type      = string
  sensitive = true
}

variable "sigma_client_secret" {
  type      = string
  sensitive = true
}
```

## Authentication

The provider authenticates with Sigma's OAuth2 client-credentials flow. Create an API client ID and secret in Sigma under **Administration** > **Developer Access**. The credentials act with the account type of the user who creates them, so most resources require credentials created by an **Admin**.

Set each value in the provider block or with an environment variable. A value in the provider block takes precedence.

| Argument | Environment variable | Required |
|---|---|---|
| `client_id` | `SIGMA_CLIENT_ID` | Yes |
| `client_secret` | `SIGMA_CLIENT_SECRET` | Yes |
| `base_url` | `SIGMA_BASE_URL` | No |
| `tenant_id` | `SIGMA_TENANT_ID` | No |
| `tenant_base_url` | `SIGMA_TENANT_BASE_URL` | No |

Keep the client secret out of version control. Pass it with `TF_VAR_sigma_client_secret` or `SIGMA_CLIENT_SECRET`, or read it from your secrets manager.

## Base URL

`base_url` defaults to `https://api.sigmacomputing.com`. Set it to the API base URL for your organization's cloud and region. Find it in Sigma under **Administration** > **Developer Access**, or see [Get started with the Sigma REST API](https://help.sigmacomputing.com/reference/get-started-sigma-api). For example, `https://aws-api.sigmacomputing.com`.

One provider block targets one organization. To manage more than one organization, define [provider aliases](https://developer.hashicorp.com/terraform/language/providers/configuration#alias-multiple-provider-configurations).

The provider sends requests only to the host in `base_url`, over HTTPS, and refuses redirects to other hosts.

## Manage child tenants

A parent organization can manage a child tenant with its own credentials. Set `tenant_id` to the tenant's organization ID. The provider exchanges the parent token for one that acts as the tenant's admin (see [Impersonate users for API calls](https://help.sigmacomputing.com/docs/impersonate-users#impersonate-users-for-api-calls)), and every resource and data source in that provider block then targets the tenant. The credentials must belong to a parent-organization user with the **Admin** account type.

```terraform
provider "sigma" {
  alias     = "customer_02"
  tenant_id = "00000000-0000-0000-0000-000000000000"
}

resource "sigma_team" "analysts" {
  provider = sigma.customer_02
  name     = "Analysts"
}
```

Use one provider alias per tenant. Terraform configures providers before it plans resources, so `tenant_id` must be a literal or a variable. It can't come from a `sigma_tenant` created in the same run; the provider returns an error instead of falling back to the parent organization.

If the tenant is hosted in a different region from the parent, set `tenant_base_url` to the tenant's API base URL (the `tenant_api_url` of the tenant in `data.sigma_tenants`). The provider still requests tokens from `base_url` and sends API calls to `tenant_base_url`.

Keep in mind:

- Changes are made as the tenant's built-in admin user (`TenantAdminRobot`), not as the user who owns the credentials.
- Manage parent-only objects, such as `sigma_tenant`, deployment policies and tenant user attribute assignments, with the parent provider block, not a tenant alias.
- Sigma doesn't accept impersonated tokens on some endpoints. See [Unsupported API endpoints](https://help.sigmacomputing.com/docs/impersonate-users#unsupported-api-endpoints). Listing connection paths is also rejected (`Cannot allow operation from an impersonation context`), so `data.sigma_connection_path` doesn't work in a tenant provider block.

## Rate limits

If Sigma responds with `429 Too Many Requests`, the provider retries up to 10 times with jittered exponential backoff (up to about three minutes in total), and briefly pauses all of its requests so parallel operations back off together. A positive `Retry-After` header is honored for up to one minute; if the wait is longer, the request fails. The provider also retries `502` and `503` responses, and `500` and `504` responses for requests other than `POST`, up to 4 times. Network errors have the same 4-retry limit, but a `POST` is retried only if establishing the connection failed. If you manage many resources, reduce load with `terraform apply -parallelism=<n>`.

If a `POST` fails with HTTP/2 `GOAWAY`, EOF, or a connection reset, the request may already have completed in Sigma. The provider reports this uncertainty instead of automatically repeating the request. Check Sigma for the created resource before applying again; import it into Terraform state if it exists.

## State and sensitive values

Some resources store sensitive values in Terraform state, such as `sigma_api_credential.client_secret`, `sigma_connection.details_json`, `sigma_api_connector_credential.credential_json`, `sigma_smtp_settings.password`, and user attribute values. Use an encrypted remote backend with restricted access.

<!-- schema generated by tfplugindocs -->
## Schema

### Optional

- `base_url` (String) Sigma API base URL. Defaults to https://api.sigmacomputing.com. Override per region. Falls back to SIGMA_BASE_URL.
- `client_id` (String) OAuth2 client ID (from Sigma admin → Developer Access). Falls back to SIGMA_CLIENT_ID.
- `client_secret` (String, Sensitive) OAuth2 client secret. Falls back to SIGMA_CLIENT_SECRET. The provider never logs this value, and provider configuration isn't stored in state.
- `tenant_base_url` (String) API base URL for the tenant's region, when it differs from `base_url`. Tokens are still requested from `base_url`. Requires `tenant_id`. Falls back to SIGMA_TENANT_BASE_URL.
- `tenant_id` (String) Organization ID of a child tenant to manage with the parent organization's credentials. The provider exchanges the parent token for one that acts as the tenant's admin, so every resource and data source in this provider block targets the tenant. The credentials must belong to a parent-org user with the Admin account type. Falls back to SIGMA_TENANT_ID.
