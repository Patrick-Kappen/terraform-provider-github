package github

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

// The data source pages through all organizations and sorts them by login without regard to case.
func TestDataSourceGithubEnterpriseOrganizationsReadAllPages(t *testing.T) {
	t.Parallel()

	var cursors []string
	mux := http.NewServeMux()
	mux.HandleFunc("/graphql", func(w http.ResponseWriter, req *http.Request) {
		body := mustRead(req.Body)
		if !strings.Contains(body, `"slug":"octo-enterprise"`) {
			t.Errorf("unexpected variables: %s", body)
		}
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(body, `"cursor":"page2"`) {
			cursors = append(cursors, "page2")
			mustWrite(w, `{"data":{"enterprise":{"organizations":{"nodes":[{"id":"O_a","databaseId":1,"login":"alpha","name":"Alpha"}],"pageInfo":{"hasNextPage":false,"endCursor":""}}}}}`)
			return
		}
		cursors = append(cursors, "first")
		mustWrite(w, `{"data":{"enterprise":{"organizations":{"nodes":[{"id":"O_z","databaseId":3,"login":"zulu","name":null},{"id":"O_b","databaseId":2,"login":"Bravo","name":"Bravo team"}],"pageInfo":{"hasNextPage":true,"endCursor":"page2"}}}}}`)
	})

	meta := &Owner{v4client: newTestGraphQLClient(mux), maxPerPage: 100}
	data := schema.TestResourceDataRaw(t, dataSourceGithubEnterpriseOrganizations().Schema, map[string]any{
		"enterprise_slug": "octo-enterprise",
	})

	if diags := dataSourceGithubEnterpriseOrganizationsRead(context.Background(), data, meta); diags.HasError() {
		t.Fatalf("unexpected error: %v", diags)
	}
	if got, want := strings.Join(cursors, ","), "first,page2"; got != want {
		t.Errorf("pages = %s, want %s", got, want)
	}
	if got := data.Id(); got != "octo-enterprise" {
		t.Errorf("id = %q, want octo-enterprise", got)
	}

	if got, want := fmt.Sprint(data.Get("logins")), "[alpha Bravo zulu]"; got != want {
		t.Errorf("logins = %s, want %s", got, want)
	}

	orgs, ok := data.Get("organizations").([]any)
	if !ok || len(orgs) != 3 {
		t.Fatalf("organizations = %v, want 3", data.Get("organizations"))
	}
	if bravo, ok := orgs[1].(map[string]any); !ok || bravo["id"] != "O_b" || bravo["database_id"] != 2 || bravo["login"] != "Bravo" || bravo["name"] != "Bravo team" {
		t.Errorf("organizations[1] = %v", orgs[1])
	}
	if zulu, ok := orgs[2].(map[string]any); !ok || zulu["name"] != "" {
		t.Errorf("organizations[2] = %v, want an empty name", orgs[2])
	}
}

// An unknown enterprise, or a token without access, is an error with the slug in it.
func TestDataSourceGithubEnterpriseOrganizationsReadError(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/graphql", func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mustWrite(w, `{"data":{"enterprise":null},"errors":[{"type":"NOT_FOUND","path":["enterprise"],"message":"Could not resolve to an Enterprise with the slug of 'nope'."}]}`)
	})

	meta := &Owner{v4client: newTestGraphQLClient(mux), maxPerPage: 100}
	data := schema.TestResourceDataRaw(t, dataSourceGithubEnterpriseOrganizations().Schema, map[string]any{
		"enterprise_slug": "nope",
	})

	diags := dataSourceGithubEnterpriseOrganizationsRead(context.Background(), data, meta)
	if !diags.HasError() || !strings.Contains(diags[0].Summary, `enterprise "nope"`) {
		t.Fatalf("expected an error with the slug, got %v", diags)
	}
}
