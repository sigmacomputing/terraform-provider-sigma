# Contributing

Thanks for helping improve the Sigma Terraform provider. Bug reports and feature
requests go in [GitHub issues](../../issues/new/choose). Report security issues
through [SECURITY.md](SECURITY.md), not in public issues.

## Development setup

Requirements: Go (version from `go.mod`), Terraform 1.5+, and `make`.

```bash
make build      # compile
make install    # build and install into ~/.terraform.d/plugins
```

### Run a local build

Add this to `~/.terraformrc` to use the build you installed:

```hcl
provider_installation {
  dev_overrides {
    "sigmacomputing/sigma" = "~/.terraform.d/plugins/registry.terraform.io/sigmacomputing/sigma/0.0.1/<os>_<arch>"
  }
  direct {}
}
```

Then run `terraform plan` against a configuration in `examples/`.

## Checks

Run these before opening a pull request. CI runs the same ones.

```bash
make test        # unit tests
make lint        # gofmt, go vet, staticcheck, errcheck
make docs-check  # regenerates docs and fails if anything under docs/ changed
```

### Acceptance tests

Acceptance tests call the real Sigma API and create and delete objects. Run them
only against a sandbox organization:

```bash
export SIGMA_CLIENT_ID=... SIGMA_CLIENT_SECRET=... SIGMA_BASE_URL=...
make acctest
```

Tests that need a warehouse are skipped unless you provide a throwaway Snowflake
service account, a scratch table, and a matching Sigma connection. The script
needs a `snow` CLI connection with admin rights on a **test** Snowflake account:

```bash
export SNOW_CONN=<snow CLI connection name> SF_ACCOUNT=<org>-<account>
eval "$(./scripts/snowflake-test-sa.sh bootstrap)"   # sets SIGMA_TEST_* variables
make acctest
./scripts/snowflake-test-sa.sh teardown              # drops everything when done
```

Some tests are skipped because they need features or fixtures that aren't
scriptable: `data.sigma_connection_table_columns` (needs a catalog-synced table
ID), `sigma_tenant` (needs multitenancy), `sigma_allowed_ip`, and
`sigma_shared_template_acceptance` (needs a cross-organization share). Run
`go test -v ./internal/services/... 2>&1 | grep SKIP` to see the current list.

### Architecture

- Built on `terraform-plugin-framework`, not SDKv2.
- Authentication uses the OAuth2 client-credentials flow
  (`golang.org/x/oauth2/clientcredentials`), with one shared token source for
  all resources.
- `hashicorp/go-retryablehttp` retries 429, 502, and 503 responses, and 500 and 504 responses for
  requests other than POST, with jittered exponential backoff. It honors
  `Retry-After` for up to a minute.
- Transport errors are retried up to four times, but POSTs are retried at this
  layer only for connection-establishment failures. A GOAWAY or lost response can
  follow a committed create, so replaying the POST could create duplicates.
  `net/http` still handles safe HTTP/2 retries for streams the peer explicitly
  reports as unprocessed.
- `internal/client` is the only package that touches `net/http`.

## Documentation

Files under `docs/` are generated. Don't edit them by hand. Edit the source,
then run `make docs`:

- Resource and attribute descriptions: the schema in `internal/services/...`.
- Examples: `examples/resources/<name>/resource.tf` and `import.sh`,
  `examples/data-sources/<name>/data-source.tf`.
- Guides: `templates/guides/`.
- Registry sidebar groups: the `subcategory` lookup in
  `templates/resources.md.tmpl` and `templates/data-sources.md.tmpl`.

## Adding a resource or data source

1. Implement it under `internal/services/<area>/` and register it in
   `Resources()` or `DataSources()` in `internal/provider/provider.go`.
2. Add unit tests and, where the test organization supports it, an acceptance test.
3. Add an example (`resource.tf` or `data-source.tf`). For resources, also add an
   `import.sh` that shows the import ID format.
4. Add the name to the `subcategory` lookup in both templates.
5. Run `make docs` and commit the generated files.

## Pull requests

- Start the title with a short area prefix, for example `feat:`, `fix:`,
  `docs:`, `ci:` or `deps:`.
- Add a line to `CHANGELOG.md` under **Unreleased** for any user-visible change.
- Every pull request needs an approving review from a code owner (see
  `.github/CODEOWNERS`) before it can merge.

## License

By contributing, you agree that your contributions are licensed under the
[Apache License, Version 2.0](LICENSE).
