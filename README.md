# Sigma Terraform Provider

[![Tests](https://github.com/sigmacomputing/terraform-provider-sigma/actions/workflows/test.yml/badge.svg)](https://github.com/sigmacomputing/terraform-provider-sigma/actions/workflows/test.yml)
[![Latest release](https://img.shields.io/github/v/release/sigmacomputing/terraform-provider-sigma)](https://github.com/sigmacomputing/terraform-provider-sigma/releases/latest)
[![Terraform Registry](https://img.shields.io/badge/registry-sigmacomputing%2Fsigma-623CE4)](https://registry.terraform.io/providers/sigmacomputing/sigma/latest)
[![License](https://img.shields.io/github/license/sigmacomputing/terraform-provider-sigma)](LICENSE)

The Sigma provider for [Terraform](https://www.terraform.io) manages a [Sigma](https://www.sigmacomputing.com) organization as code through Sigma's [REST API](https://help.sigmacomputing.com/reference): users, teams and account types, warehouse connections and grants, workspaces and folders, user attributes, tenants, organization settings, and more.

Documentation:
[Sigma documentation](https://help.sigmacomputing.com/docs/terraform-provider)
| [Registry reference](https://registry.terraform.io/providers/sigmacomputing/sigma/latest/docs)
| [Changelog](CHANGELOG.md)
| [Contributing](CONTRIBUTING.md)
| [Security policy](SECURITY.md)

> **Status:** the provider is pre-1.0. Resources and attributes can change between minor versions, and breaking changes are listed in the [changelog](CHANGELOG.md). Pin a minor version (`~> 0.16`) and read the changelog before you upgrade.

> **Security:** to report a security issue, use Sigma's [Vulnerability Disclosure Program](https://www.sigmacomputing.com/product/vdp). Don't open a public GitHub issue.

## Requirements

The provider is free to download and use. To use it, you need the following:

- [Terraform](https://developer.hashicorp.com/terraform/install) 1.0 or later. Importing with `import` blocks requires 1.5 or later.
- A Sigma organization and an **API client ID and secret**, created under **Administration** > **Developer Access**. Most resources require the credentials be assigned to a user with an **Admin** account type.
- Your organization's **API base URL**, also available at **Administration** > **Developer Access**. The URL depends on your cloud and region, for example `https://aws-api.sigmacomputing.com`.

Release binaries are built for Linux, macOS, and Windows on `amd64` and `arm64`, plus `386` for Linux and Windows.

## Quickstart

Quickly get started using the Sigma Terraform provider:

```hcl
terraform {
  required_providers {
    sigma = {
      source  = "sigmacomputing/sigma"
      version = "~> 0.16"
    }
  }
}

# Or set SIGMA_BASE_URL, SIGMA_CLIENT_ID, and SIGMA_CLIENT_SECRET instead.
provider "sigma" {
  base_url      = "https://aws-api.sigmacomputing.com"
  client_id     = var.sigma_client_id
  client_secret = var.sigma_client_secret
}

resource "sigma_team" "analytics" {
  name = "Analytics"
}

resource "sigma_member" "jane" {
  email       = "jane@example.com"
  first_name  = "Jane"
  last_name   = "Doe"
  member_type = "build"
}

resource "sigma_team_membership" "jane_analytics" {
  team_id   = sigma_team.analytics.id
  member_id = sigma_member.jane.id
}
```

```bash
terraform init   # download the provider
terraform plan   # preview changes
terraform apply  # create the resources
```

Keep the client secret out of version control. Pass it with `TF_VAR_sigma_client_secret` or `SIGMA_CLIENT_SECRET`, or read it from your secrets manager.

One provider block targets one organization. To manage several organizations, such as for Sigma Tenants, use [provider aliases](https://developer.hashicorp.com/terraform/language/providers/configuration#alias-multiple-provider-configurations). To bring existing Sigma objects under Terraform, see the **Import** section on each resource page in the [registry docs](https://registry.terraform.io/providers/sigmacomputing/sigma/latest/docs).

For authentication options, air-gapped installation, importing, and troubleshooting, see [Get started with the Sigma Terraform provider](https://help.sigmacomputing.com/docs/terraform-provider) in the Sigma documentation. The [`examples/`](examples/) directory has one configuration for each resource and data source.

## What you can manage

The groups below match the registry's sections. The [registry docs](https://registry.terraform.io/providers/sigmacomputing/sigma/latest/docs) contain the full reference.

| Area | Resources | Data sources |
|---|---|---|
| **Identity & Access** | `sigma_member`, `sigma_member_account_type`, `sigma_team`, `sigma_team_membership`, `sigma_account_type`, `sigma_api_credential`, `sigma_user_attribute`, `sigma_user_attribute_team_assignment`, `sigma_user_attribute_user_assignment`, `sigma_user_attribute_tenant_assignment` | `sigma_member`, `sigma_members`, `sigma_member_teams`, `sigma_teams`, `sigma_team_user_attributes`, `sigma_account_types`, `sigma_account_type_permissions`, `sigma_whoami` |
| **Connections & Integrations** | `sigma_connection`, `sigma_connection_grant`, `sigma_connection_path_grant`, `sigma_source_swap_policy`, `sigma_storage_integration`, `sigma_api_connector`, `sigma_api_connector_credential`, `sigma_api_connector_grant`, `sigma_jwk_set`, `sigma_jwk_set_key` | `sigma_connection`, `sigma_connections`, `sigma_connection_path`, `sigma_connection_table_columns`, `sigma_storage_integrations`, `sigma_api_connectors`, `sigma_api_connector_credentials` |
| **Workspaces & Content** | `sigma_workspace`, `sigma_workspace_grant`, `sigma_folder`, `sigma_tag`, `sigma_plugin`, `sigma_shared_template_acceptance` | `sigma_workspaces`, `sigma_workbook`, `sigma_workbooks`, `sigma_tags`, `sigma_tag_workbooks`, `sigma_template`, `sigma_templates`, `sigma_shared_templates`, `sigma_plugins` |
| **Organization** | `sigma_organization_settings`, `sigma_smtp_settings`, `sigma_allowed_ip`, `sigma_saml_service_provider_certificate` | `sigma_allowed_ips`, `sigma_saml_service_providers` |
| **Tenants & Deployment** | `sigma_tenant`, `sigma_tenant_deployment_capability`, `sigma_deployment_policy`, `sigma_deployment_policy_file`, `sigma_deployment_policy_tenant` | `sigma_deployment_policy_tenants` |

## Behavior to know before you apply

Each resource page in the registry docs describes its lifecycle. These behaviors have the biggest impact on a production organization:

- **`sigma_member`:** creating a member sends an email invitation unless you set `send_invite = false`. Destroying a member deactivates the member. It doesn't delete the member, and the email address stays reserved.
- **`sigma_workspace`:** destroying a workspace permanently deletes it and everything in it. Sigma can't recover a deleted workspace.
- **`sigma_connection`:** `details_json` is write-only because Sigma doesn't return credentials. After an import, the next plan proposes an update unless you add `lifecycle { ignore_changes = [details_json] }`. Destroying a connection breaks content that uses it.
- **`sigma_account_type`:** changing `permissions` updates the account type in place. Sigma has no endpoint to change a name or description, so renaming creates a new account type, moves its members, and deletes the old one (the ID changes, and references such as SSO or SCIM role mappings don't follow). Changing only `description` replaces the account type.
- **`sigma_api_credential`:** Sigma returns `client_secret` only once, at creation. The only copy is in your state. Destroying the resource revokes the credential immediately.
- **`sigma_workspace_grant`:** the `permission` value is the API value, not the label in Sigma. `view` is Can view, `explore` is Can explore, `organize` is Can contribute, and `edit` is Can manage.

## Data handling and state security

- **Where it runs.** The provider runs wherever you run Terraform, on a laptop or in CI. Sigma doesn't host or operate it.
- **What it connects to.** It calls only the Sigma API host in `base_url`, over HTTPS, and refuses redirects to other hosts. It has no telemetry.
- **What it reads.** It reads configuration and metadata for the objects you manage or look up, such as member names and emails, teams, account types, connection settings, workspace and folder names, grants, and user attribute values. It doesn't read data in your workbooks, data models, or connected warehouses, and it doesn't query any warehouse.
- **What lands in state.** Some values are stored in your Terraform state by design:
  - `sigma_api_credential.client_secret`
  - `sigma_connection.details_json` (warehouse credentials you supply)
  - `sigma_api_connector_credential.credential_json`
  - `sigma_smtp_settings.password`
  - `sigma_user_attribute.default_value` and the `sigma_user_attribute_*_assignment` values

Use an encrypted remote backend with restricted access, such as S3 with KMS, HCP Terraform, Azure Blob Storage, or GCS with customer-managed keys. Local state files aren't suitable for configurations that handle real credentials. Use a dedicated API credential, rotate it regularly, and treat `TF_LOG` output as sensitive even though known secret fields are masked.

## Support

Report bugs and request features in [GitHub issues](https://github.com/sigmacomputing/terraform-provider-sigma/issues). For questions about Sigma itself, see the [Sigma help center](https://help.sigmacomputing.com).

To build the provider, run tests, or contribute a change, see [CONTRIBUTING.md](CONTRIBUTING.md).

## License and legal notices

Sigma Terraform Provider<br>
Copyright 2026 Sigma Computing, Inc.

Sigma Terraform Provider (the “application”) is licensed by Sigma Computing, Inc. (“Sigma”) under the [Apache License, Version 2.0](LICENSE) (the “License”).

The application is not a part of Sigma’s services provided under Sigma’s Main Services Agreement and other similar commercial agreements between Sigma and its customers. The provision, access, installation, download, and use of the application are governed solely by the License; and you may not use the application except in compliance with the License. Unless required by applicable law or agreed to in writing, the application is distributed on an “as-is” basis, without warranties or conditions of any kind, either express or implied. Your use of the application is at your own risk, and Sigma has no obligation to support your use of this application.
