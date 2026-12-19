# Changelog

All notable changes to `terraform-provider-sigma` are documented here.
Format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and
this project follows [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## Unreleased

## v0.18.0

### Upgrade notes

- `sigma_connection`: `restore_archived` defaults to `true`. If an archived connection with the same name exists, creating a connection restores it, keeping its ID, instead of making a new one. Set `restore_archived = false` to keep the old behavior.
- Provider: with the new `tenant_id`, one provider block manages one child tenant. Keep parent-only resources, such as `sigma_tenant` and deployment policies, in a provider block without `tenant_id`.

### Added

- Provider: new `tenant_id` and `tenant_base_url` (or `SIGMA_TENANT_ID` and `SIGMA_TENANT_BASE_URL`). With `tenant_id` set, a provider block manages that child tenant with the parent organization's credentials, acting as the tenant's admin. Use one provider alias per tenant. `tenant_base_url` sends API calls to a tenant in another region. `data.sigma_connection_path` doesn't work in a tenant provider block, because Sigma rejects impersonated tokens there. See "Manage child tenants" in the provider docs.
- `sigma_connection`: new `restore_archived`, default `true`. On create, if an archived connection with the same name exists, the provider restores it instead of creating a new one. It keeps its ID, so workbooks, data models and grants built on it keep working, and its details and settings are replaced from your configuration. This covers re-applying after a connection is deleted in the UI, and destroying and re-creating a connection. Set `restore_archived = false` to always create a new connection.
- `data.sigma_tenants`: lists the tenant organizations under this organization, with an optional `search` on name, slug or creator. Each entry has `id`, `name`, `slug`, `parent_org_id`, `tenant_cloud_provider`, `tenant_region`, `tenant_api_url`, `created_at` and `updated_at`.

### Security

- Built with Go 1.26.12 and `golang.org/x/net` v0.64.0, fixing three `net/http` vulnerabilities reported by `govulncheck`: GO-2026-7049 (HTTPS-proxy HTTP/2 connection pooling), GO-2026-7051 (IDNA CPU use) and GO-2026-7052 (ReverseProxy trailers). GO-2026-7051 and GO-2026-7052 also affect `golang.org/x/net` itself.

### Fixed

- `sigma_connection`, `sigma_connection_grant`, `sigma_connection_path_grant`: a connection archived in Sigma (for example, deleted in the UI) made refresh fail with `Read connection failed (code=connection_archived)`, and destroying its grants failed the same way. The connection and its grants are now removed from state with a warning. Destroy ignores an already-archived connection or grant.
- `sigma_user_attribute_team_assignment`, `sigma_user_attribute_user_assignment`, `sigma_user_attribute_tenant_assignment`: assigning one attribute to many teams, users or tenants in a single apply could lose some assignments while apply reported success. Sigma drops concurrent assignment writes to the same attribute and still returns `200`. The provider now makes these writes one at a time per attribute and reads back each one, re-sending it once if it's missing and failing with an error if it still isn't there. Writes to different attributes still run in parallel.
- Rate limits: the provider gave up on `429 Too Many Requests` after about 4 seconds, because Sigma sends `Retry-After: 0` and every retry waited a flat second. 429s are now retried up to 10 times with jittered exponential backoff, and a 429 briefly pauses all of the provider's requests so parallel operations back off together. `5xx` and network-error retries stay at up to 4 per request.
- `sigma_team`: changing only `description` (or `name`) failed with `400 Expecting "public" | "private" at visibility` when `visibility` wasn't set, because an empty visibility was sent. Unset `visibility` and `description` now keep the team's current values.
- `sigma_workspace_grant`: a workspace deleted (archived) in Sigma made `terraform plan` and `destroy` fail with `409 ... archived (code=inode_archived)` on "List workspace grants". The grant is now treated as removed, with a warning, so plan proposes recreating it and destroy skips it. `sigma_workspace` and `sigma_folder` warn the same way when they find their workspace or folder archived, and `sigma_folder` destroy tolerates an archived folder.

## v0.17.0

### Upgrade notes

- `sigma_connection`: a rename sends only the name. Changing `details_json` or a setting re-sends the full `details_json`, including credentials, so keep them current in your configuration. With `ignore_changes = [details_json]` (for example, on imported connections), renames work but settings changes fail.
- `sigma_user_attribute`: an attribute with a description in Sigma but none in your configuration has it cleared on the next apply. Set `description` to keep it.
- `sigma_team_membership`: `is_team_admin` defaults to the current status, so upgrading changes nothing. To revoke admin, set it to `false`; removing the attribute doesn't revoke it.

### Added

- `sigma_tenant`: new computed `tenant_cloud_provider`, `tenant_region` and `tenant_api_url`, as reported by Sigma.
- `sigma_api_connector_credential`: new computed `credential_revision`. If the secret is changed outside Terraform, the next plan re-applies `credential_json`; updates fail instead of overwriting a newer change. OAuth authorization-code/password and secret-manager credentials, which Sigma only lets you change in the UI, are excluded.
- `sigma_connection`: new optional `schedule_pool_size`, `catalog_pool_size`, `result_pool_size`, `timeout_secs` and `use_friendly_names`, with drift detection. Leaving one unset keeps Sigma's current value, and removing one later does not reset it.
- `sigma_team_membership`: new optional `is_team_admin` to grant or revoke team admin status in place. When it's unset, the provider reports the current status and doesn't change it, so admins granted in the Sigma UI are kept on upgrade. Removing the attribute doesn't revoke admin; set it to `false` instead.

### Changed

- `sigma_connection`: changes to `details_json` or a setting use `PUT /v2/connections/{id}` and re-send `name` and the full `details_json`, including credentials. A rename alone still uses the deprecated `PATCH` and never re-sends credentials. `lifecycle { ignore_changes = [details_json] }` is supported for managing only the name and grants: renames work, while a settings change fails with an error instead of re-sending stale details (unless the configured `details_json` matches what Terraform last sent).
- `sigma_connection`: the docs cover `clickHouse` connections and the `sshTunnel`, `tlsServerName` and `jwkSetId` options inside `details_json`.
- `sigma_user_attribute`: changing `name`, `description` or `default_value` updates the attribute in place instead of replacing it. Replacing deleted the attribute and with it every team and user assignment. Removing `default_value` or `description` clears it. If an attribute has a description set in Sigma but none in your configuration, the next plan clears it.
- Docs: rewrote the README for end users, added a registry provider page with authentication, base URL, and rate limit sections, and corrected the `client_secret` state wording in the getting-started guide.
- The provider description now covers the full set of managed areas.

### Fixed

- `sigma_tenant`: renaming a tenant (or changing its slug) no longer plans a destroy and recreate of the tenant organization when `cloud_provider` isn't set. `cloud_provider` keeps its configured value: Sigma doesn't return it, so it was read back empty, which also caused errors after apply and a replacement after import. The docs list the new `aws-ch`, `aws-in` and `gcp-uk` regions and the missing `azure-au`.
- `sigma_api_connector_credential`: the `allowlist` description no longer suggests `"*"`, which Sigma rejects.
- `sigma_connection`: changes to `details_json` (for example a rotated password or a new warehouse) were silently ignored, because Sigma's deprecated `PATCH` endpoint drops `details`. Updates now use `PUT`, which applies them.

## v0.16.2

### Fixed

- Docs: examples pin `~> 0.16`, the getting-started guide has current resource counts, an accurate list of what's stored in state, and links that work on the registry.

## v0.16.1

### Fixed

- Registry docs: resource and data source pages showed their page metadata as text at the top, and weren't grouped into sections in the sidebar.

## v0.16.0

First public release, licensed under the Apache License 2.0.

- 35 resources and 27 data sources covering identity and access, connections and integrations, workspaces and content, organization settings, and tenants and deployment. See the [registry docs](https://registry.terraform.io/providers/sigmacomputing/sigma/latest/docs).
- Every resource supports `terraform import`.
- Releases are built and signed in CI, with a build provenance attestation per artifact. Release archives include `LICENSE` and `NOTICE`.
