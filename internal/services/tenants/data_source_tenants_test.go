package tenants

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sigmacomputing/terraform-provider-sigma/internal/client"
)

func TestListTenants_PagesAndSearch(t *testing.T) {
	var searches, sizes []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v2/auth/token" {
			_, _ = w.Write([]byte(`{"access_token":"t","token_type":"bearer","expires_in":3600}`))
			return
		}
		if r.URL.Path != "/v2/tenants" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		searches = append(searches, r.URL.Query().Get("search"))
		sizes = append(sizes, r.URL.Query().Get("pageSize"))
		if r.URL.Query().Get("pageToken") == "" {
			_, _ = w.Write([]byte(`{"entries":[{"tenantOrganizationId":"t1","tenantOrganizationName":"Acme","tenantOrganizationSlug":"acme"}],"nextPageToken":"p2"}`))
			return
		}
		_, _ = w.Write([]byte(`{"entries":[{"tenantOrganizationId":"t2","tenantOrganizationName":"Acme EU","tenantOrganizationSlug":"acme-eu","tenantRegion":"eu-west-1"}]}`))
	}))
	defer srv.Close()
	c, err := client.New(context.Background(), client.Config{BaseURL: srv.URL, ClientID: "id", ClientSecret: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := listTenants(context.Background(), c, "acme")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].TenantOrganizationID != "t1" || got[1].TenantRegion != "eu-west-1" {
		t.Fatalf("got %+v", got)
	}
	if len(searches) != 2 || searches[0] != "acme" || searches[1] != "acme" {
		t.Errorf("search not sent on every page: %v", searches)
	}
	if sizes[0] != "1000" || sizes[1] != "1000" {
		t.Errorf("pageSize not 1000 on every page: %v", sizes)
	}
}
