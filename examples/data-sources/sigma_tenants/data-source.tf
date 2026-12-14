# All tenant organizations.
data "sigma_tenants" "all" {}

# Look up one tenant by slug (search also matches name and creator, so filter exactly).
data "sigma_tenants" "acme" {
  search = "acme"
}

output "acme_tenant_id" {
  value = one([for t in data.sigma_tenants.acme.tenants : t.id if t.slug == "acme"])
}
