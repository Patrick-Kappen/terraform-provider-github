package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/go-github/v92/github"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/shurcooL/githubv4"
)

func TestIsSAMLEnforcementError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		err      error
		expected bool
	}{
		{
			name:     "nil error",
			err:      nil,
			expected: false,
		},
		{
			name: "GitHub ErrorResponse with SAML enforcement",
			err: &github.ErrorResponse{
				Response: &http.Response{StatusCode: 403},
				Message:  "Resource protected by organization SAML enforcement. You must grant your Personal Access token access to this organization.",
			},
			expected: true,
		},
		{
			name: "GitHub ErrorResponse 403 without SAML message",
			err: &github.ErrorResponse{
				Response: &http.Response{StatusCode: 403},
				Message:  "Forbidden",
			},
			expected: false,
		},
		{
			name: "GitHub ErrorResponse 404",
			err: &github.ErrorResponse{
				Response: &http.Response{StatusCode: 404},
				Message:  "Not Found",
			},
			expected: false,
		},
		{
			name:     "plain error with SAML enforcement message",
			err:      errors.New("Resource protected by organization SAML enforcement"),
			expected: true,
		},
		{
			name:     "plain error without SAML message",
			err:      errors.New("some other error"),
			expected: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			result := isSAMLEnforcementError(tc.err)
			if result != tc.expected {
				t.Errorf("isSAMLEnforcementError(%v) = %v, want %v", tc.err, result, tc.expected)
			}
		})
	}
}

func TestAccGithubEnterpriseOrganization(t *testing.T) {
	t.Parallel()

	t.Run("creates and updates an enterprise organization without error", func(t *testing.T) {
		t.Parallel()

		randomID := acctest.RandStringFromCharSet(5, acctest.CharSetAlphaNum)
		orgName := fmt.Sprintf("%s%s", testResourcePrefix, randomID)

		desc := "Initial org description"
		updatedDesc := "Updated org description"

		config := fmt.Sprintf(`
			data "github_enterprise" "enterprise" {
			slug = "%s"
			}

			data "github_user" "current" {
			username = ""
			}

			resource "github_enterprise_organization" "org" {
			enterprise_id = data.github_enterprise.enterprise.id
			name          = "%s"
			description   = "%s"
			billing_email = data.github_user.current.email
			admin_logins  = [
				data.github_user.current.login
			]
			}
			`, testAccConf.enterpriseSlug, orgName, desc)

		checks := map[string]resource.TestCheckFunc{
			"before": resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttrSet(
					"github_enterprise_organization.org", "enterprise_id",
				),
				resource.TestCheckResourceAttrSet(
					"github_enterprise_organization.org", "database_id",
				),
				resource.TestCheckResourceAttr(
					"github_enterprise_organization.org", "name",
					orgName,
				),
				resource.TestCheckResourceAttr(
					"github_enterprise_organization.org", "description",
					desc,
				),
				resource.TestCheckResourceAttrSet(
					"github_enterprise_organization.org", "billing_email",
				),
				resource.TestCheckResourceAttr(
					"github_enterprise_organization.org", "admin_logins.#",
					"1",
				),
			),
			"after": resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"github_enterprise_organization.org", "description",
					updatedDesc,
				),
			),
		}

		resource.Test(t, resource.TestCase{
			PreCheck:          func() { skipUnlessEnterprise(t) },
			ProviderFactories: providerFactories,
			Steps: []resource.TestStep{
				{
					Config: config,
					Check:  checks["before"],
				},
				{
					Config: strings.Replace(config,
						desc,
						updatedDesc, 1),
					Check: checks["after"],
				},
			},
		})
	})

	t.Run("deletes an enterprise organization without error", func(t *testing.T) {
		t.Parallel()

		randomID := acctest.RandStringFromCharSet(5, acctest.CharSetAlphaNum)
		orgName := fmt.Sprintf("%s%s", testResourcePrefix, randomID)

		config := fmt.Sprintf(`
			data "github_enterprise" "enterprise" {
				slug = "%s"
			}

			data "github_user" "current" {
				username = ""
			}

			resource "github_enterprise_organization" "org" {
				enterprise_id = data.github_enterprise.enterprise.id
				name          = "%s"
				billing_email = data.github_user.current.email
				admin_logins  = [
					data.github_user.current.login
				]
			}
			`, testAccConf.enterpriseSlug, orgName)

		resource.Test(t, resource.TestCase{
			PreCheck:          func() { skipUnlessEnterprise(t) },
			ProviderFactories: providerFactories,
			Steps: []resource.TestStep{
				{
					Config:  config,
					Destroy: true,
				},
			},
		})
	})

	t.Run("creates and updates org with display name", func(t *testing.T) {
		t.Parallel()

		randomID := acctest.RandStringFromCharSet(5, acctest.CharSetAlphaNum)
		orgName := fmt.Sprintf("tf-acc-test-displayname%s", randomID)

		displayName := fmt.Sprintf("Tf Acc Test displayname %s", randomID)
		updatedDisplayName := fmt.Sprintf("Updated Tf Acc Test Display Name %s", randomID)

		desc := "Initial org description"
		updatedDesc := "Updated org description"

		config := fmt.Sprintf(`
			data "github_enterprise" "enterprise" {
			slug = "%s"
			}

			data "github_user" "current" {
			username = ""
			}

			resource "github_enterprise_organization" "org" {
			enterprise_id = data.github_enterprise.enterprise.id
			name          = "%s"
			display_name  = "%s"
			description   = "%s"
			billing_email = data.github_user.current.email
			admin_logins  = [
				data.github_user.current.login
			]
			}
			`, testAccConf.enterpriseSlug, orgName, displayName, desc)

		checks := map[string]resource.TestCheckFunc{
			"before": resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttrSet(
					"github_enterprise_organization.org", "enterprise_id",
				),
				resource.TestCheckResourceAttr(
					"github_enterprise_organization.org", "name",
					orgName,
				),
				resource.TestCheckResourceAttr(
					"github_enterprise_organization.org", "display_name",
					displayName,
				),
				resource.TestCheckResourceAttr(
					"github_enterprise_organization.org", "description",
					desc,
				),
				resource.TestCheckResourceAttrSet(
					"github_enterprise_organization.org", "billing_email",
				),
				resource.TestCheckResourceAttr(
					"github_enterprise_organization.org", "admin_logins.#",
					"1",
				),
			),
			"after": resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"github_enterprise_organization.org", "description",
					updatedDesc,
				),
				resource.TestCheckResourceAttr(
					"github_enterprise_organization.org", "display_name",
					updatedDisplayName,
				),
			),
		}

		resource.Test(t, resource.TestCase{
			PreCheck:          func() { skipUnlessEnterprise(t) },
			ProviderFactories: providerFactories,
			Steps: []resource.TestStep{
				{
					Config: config,
					Check:  checks["before"],
				},
				{
					Config: strings.Replace(
						strings.Replace(config,
							displayName,
							updatedDisplayName, 1),
						desc,
						updatedDesc, 1,
					),
					Check: checks["after"],
				},
			},
		})
	})

	t.Run("creates org without display name, set and update display name", func(t *testing.T) {
		t.Parallel()

		randomID := acctest.RandStringFromCharSet(5, acctest.CharSetAlphaNum)
		orgName := fmt.Sprintf("tf-acc-test-adddisplayname%s", randomID)

		displayName := fmt.Sprintf("Tf Acc Test Add displayname %s", randomID)
		updatedDisplayName := fmt.Sprintf("Updated Tf Acc Test Add Display Name %s", randomID)

		desc := "Initial org description"
		updatedDesc := "Updated org description"

		configWithoutDisplayName := fmt.Sprintf(`
			data "github_enterprise" "enterprise" {
			slug = "%s"
			}

			data "github_user" "current" {
			username = ""
			}

			resource "github_enterprise_organization" "org" {
			enterprise_id = data.github_enterprise.enterprise.id
			name          = "%s"
			description   = "%s"
			billing_email = data.github_user.current.email
			admin_logins  = [
				data.github_user.current.login
			]
			}
			`, testAccConf.enterpriseSlug, orgName, desc)

		configWithDisplayName := fmt.Sprintf(`
			data "github_enterprise" "enterprise" {
				slug = "%s"
			}

			data "github_user" "current" {
				username = ""
			}

			resource "github_enterprise_organization" "org" {
				enterprise_id = data.github_enterprise.enterprise.id
				name          = "%s"
				display_name  = "%s"
				description   = "%s"
				billing_email = data.github_user.current.email
				admin_logins  = [
				data.github_user.current.login
				]
			}
				`, testAccConf.enterpriseSlug, orgName, displayName, desc)

		checks := map[string]resource.TestCheckFunc{
			"create": resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttrSet(
					"github_enterprise_organization.org", "enterprise_id",
				),
				resource.TestCheckResourceAttr(
					"github_enterprise_organization.org", "name",
					orgName,
				),
				resource.TestCheckResourceAttr(
					"github_enterprise_organization.org", "description",
					desc,
				),
				resource.TestCheckResourceAttrSet(
					"github_enterprise_organization.org", "billing_email",
				),
				resource.TestCheckResourceAttr(
					"github_enterprise_organization.org", "admin_logins.#",
					"1",
				),
			),
			"set": resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"github_enterprise_organization.org", "description",
					desc,
				),
				resource.TestCheckResourceAttr(
					"github_enterprise_organization.org", "display_name",
					displayName,
				),
			),
			"updateDisplayName": resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"github_enterprise_organization.org", "description",
					desc,
				),
				resource.TestCheckResourceAttr(
					"github_enterprise_organization.org", "display_name",
					updatedDisplayName,
				),
			),
			"updateDesc": resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"github_enterprise_organization.org", "description",
					updatedDesc,
				),
				resource.TestCheckResourceAttr(
					"github_enterprise_organization.org", "display_name",
					updatedDisplayName,
				),
			),
			"unset": resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"github_enterprise_organization.org", "description",
					desc,
				),
			),
		}

		resource.Test(t, resource.TestCase{
			PreCheck:          func() { skipUnlessEnterprise(t) },
			ProviderFactories: providerFactories,
			Steps: []resource.TestStep{
				{
					Config: configWithoutDisplayName,
					Check:  checks["create"],
				},
				{
					Config: configWithDisplayName,
					Check:  checks["set"],
				},
				{
					Config: strings.Replace(configWithDisplayName,
						displayName,
						updatedDisplayName, 1),
					Check: checks["updateDisplayName"],
				},
				{
					Config: strings.Replace(
						strings.Replace(configWithDisplayName,
							displayName,
							updatedDisplayName, 1),
						desc,
						updatedDesc, 1,
					),
					Check: checks["updateDesc"],
				},
				{
					Config: configWithoutDisplayName,
					Check:  checks["unset"],
				},
			},
		})
	})

	t.Run("imports enterprise organization without error", func(t *testing.T) {
		t.Parallel()

		randomID := acctest.RandStringFromCharSet(5, acctest.CharSetAlphaNum)
		orgName := fmt.Sprintf("tf-acc-test-import%s", randomID)

		config := fmt.Sprintf(`
			data "github_enterprise" "enterprise" {
				slug = "%s"
			}

			data "github_user" "current" {
				username = ""
			}

			resource "github_enterprise_organization" "org" {
				enterprise_id = data.github_enterprise.enterprise.id
				name          = "%s"
				billing_email = data.github_user.current.email
				admin_logins  = [
				data.github_user.current.login
				]
			}
				`, testAccConf.enterpriseSlug, orgName)

		check := resource.ComposeTestCheckFunc()

		resource.Test(t, resource.TestCase{
			PreCheck:          func() { skipUnlessEnterprise(t) },
			ProviderFactories: providerFactories,
			Steps: []resource.TestStep{
				{
					Config: config,
					Check:  check,
				},
				{
					ResourceName:      "github_enterprise_organization.org",
					ImportState:       true,
					ImportStateVerify: true,
					ImportStateId:     fmt.Sprintf(`%s/%s`, testAccConf.enterpriseSlug, orgName),
				},
			},
		})
	})

	t.Run("imports enterprise organization invalid enterprise name", func(t *testing.T) {
		t.Parallel()

		randomID := acctest.RandStringFromCharSet(5, acctest.CharSetAlphaNum)
		orgName := fmt.Sprintf("tf-acc-test-adddisplayname%s", randomID)

		config := fmt.Sprintf(`
			data "github_enterprise" "enterprise" {
				slug = "%s"
			}

			data "github_user" "current" {
				username = ""
			}

			resource "github_enterprise_organization" "org" {
				enterprise_id = data.github_enterprise.enterprise.id
				name          = "%s"
				description   = "org description"
				billing_email = data.github_user.current.email
				admin_logins  = [
				data.github_user.current.login
				]
			}
				`, testAccConf.enterpriseSlug, orgName)

		check := resource.ComposeTestCheckFunc()

		resource.Test(t, resource.TestCase{
			PreCheck:          func() { skipUnlessEnterprise(t) },
			ProviderFactories: providerFactories,
			Steps: []resource.TestStep{
				{
					Config: config,
					Check:  check,
				},
				{
					ResourceName:  "github_enterprise_organization.org",
					ImportState:   true,
					ImportStateId: fmt.Sprintf(`%s/%s`, randomID, orgName),
					ExpectError:   regexp.MustCompile("Could not resolve to a Business with the URL slug of .*"),
				},
			},
		})
	})

	t.Run("imports enterprise organization invalid organization name", func(t *testing.T) {
		t.Parallel()

		randomID := acctest.RandStringFromCharSet(5, acctest.CharSetAlphaNum)
		orgName := fmt.Sprintf("tf-acc-test-adddisplayname%s", randomID)

		config := fmt.Sprintf(`
			data "github_enterprise" "enterprise" {
				slug = "%s"
			}

			data "github_user" "current" {
				username = ""
			}

			resource "github_enterprise_organization" "org" {
				enterprise_id = data.github_enterprise.enterprise.id
				name          = "%s"
				description   = "org description"
				billing_email = data.github_user.current.email
				admin_logins  = [
				data.github_user.current.login
				]
			}
				`, testAccConf.enterpriseSlug, orgName)

		check := resource.ComposeTestCheckFunc()

		resource.Test(t, resource.TestCase{
			PreCheck:          func() { skipUnlessEnterprise(t) },
			ProviderFactories: providerFactories,
			Steps: []resource.TestStep{
				{
					Config: config,
					Check:  check,
				},
				{
					ResourceName:  "github_enterprise_organization.org",
					ImportState:   true,
					ImportStateId: fmt.Sprintf(`%s/%s`, testAccConf.enterpriseSlug, randomID),
					ExpectError:   regexp.MustCompile("Could not resolve to an Organization with the login of .*"),
				},
			},
		})
	})
}

func TestResourceGithubEnterpriseOrganizationCreateSetsDatabaseID(t *testing.T) {
	t.Parallel()

	const createResponse = `{
  "data": {
    "createEnterpriseOrganization": {
      "organization": {
        "id": "O_kgDOCg7Zxw",
        "databaseId": 168828871
      }
    }
  }
}`

	mux := http.NewServeMux()
	mux.HandleFunc("/graphql", func(w http.ResponseWriter, req *http.Request) {
		body := mustRead(req.Body)
		if !strings.Contains(body, "createEnterpriseOrganization") {
			t.Errorf("unexpected GraphQL call: %s", body)
		}
		if !strings.Contains(body, "databaseId") {
			t.Errorf("mutation does not select databaseId: %s", body)
		}
		w.Header().Set("Content-Type", "application/json")
		mustWrite(w, createResponse)
	})

	meta := &Owner{
		v4client: newTestGraphQLClient(mux),
	}

	data := schema.TestResourceDataRaw(t, resourceGithubEnterpriseOrganization().Schema, map[string]any{
		"enterprise_id": "E_kgDNAbc",
		"name":          "some-awesome-org",
		"billing_email": "octocat@octo.cat",
		"admin_logins":  []any{"octocat"},
	})

	if diags := resourceGithubEnterpriseOrganizationCreate(context.Background(), data, meta); diags.HasError() {
		t.Fatalf("unexpected error: %v", diags)
	}

	if got, want := data.Id(), "O_kgDOCg7Zxw"; got != want {
		t.Errorf("id = %q, want %q", got, want)
	}

	// database_id must be populated during create because the provider does not read after write,
	// and other resources reference it within the same apply.
	got, ok := data.Get("database_id").(int)
	if !ok {
		t.Fatalf("database_id is %T, want int", data.Get("database_id"))
	}
	if want := 168828871; got != want {
		t.Errorf("database_id = %d, want %d", got, want)
	}
}

func TestResourceGithubEnterpriseOrganizationCreateUsesDisplayNameAsProfileName(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/graphql", func(w http.ResponseWriter, req *http.Request) {
		body := mustRead(req.Body)
		if !strings.Contains(body, `"profileName":"Some Awesome Org"`) {
			t.Errorf("mutation does not use display_name as profileName: %s", body)
		}
		w.Header().Set("Content-Type", "application/json")
		mustWrite(w, `{"data":{"createEnterpriseOrganization":{"organization":{"id":"O_kgDOCg7Zxw","databaseId":1}}}}`)
	})

	meta := &Owner{v4client: newTestGraphQLClient(mux)}

	data := schema.TestResourceDataRaw(t, resourceGithubEnterpriseOrganization().Schema, map[string]any{
		"enterprise_id": "E_kgDNAbc",
		"name":          "some-awesome-org",
		"display_name":  "Some Awesome Org",
		"billing_email": "octocat@octo.cat",
		"admin_logins":  []any{"octocat"},
	})

	if diags := resourceGithubEnterpriseOrganizationCreate(context.Background(), data, meta); diags.HasError() {
		t.Fatalf("unexpected error: %v", diags)
	}
}

func TestResourceGithubEnterpriseOrganizationReadFailsWithoutOrganizationAccess(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/graphql", func(w http.ResponseWriter, req *http.Request) {
		body := mustRead(req.Body)
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(body, "membersWithRole") {
			mustWrite(w, `{"data":{"node":{"membersWithRole":null}},"errors":[{"type":"FORBIDDEN","message":"Resource not accessible by integration"}]}`)
			return
		}
		mustWrite(w, `{"data":{"node":{"id":"O_kgDOCg7Zxw","databaseId":168828871,"name":"Some Awesome Org","login":"some-awesome-org","description":"Created with terraform"}}}`)
	})

	meta := &Owner{v4client: newTestGraphQLClient(mux), maxPerPage: 100}

	data := schema.TestResourceDataRaw(t, resourceGithubEnterpriseOrganization().Schema, map[string]any{
		"enterprise_id": "E_kgDNAbc",
		"name":          "some-awesome-org",
		"billing_email": "octocat@octo.cat",
		"admin_logins":  []any{"octocat"},
	})
	data.SetId("O_kgDOCg7Zxw")

	diags := resourceGithubEnterpriseOrganizationRead(context.Background(), data, meta)
	if !diags.HasError() || !strings.Contains(diags[0].Summary, "Resource not accessible by integration") {
		t.Fatalf("expected not accessible error, got %v", diags)
	}
}

// With a token, Read keeps reading the billing email through GraphQL, so the token needs no other permissions
// than before.
func TestResourceGithubEnterpriseOrganizationReadWithOrganizationAccess(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/graphql", func(w http.ResponseWriter, req *http.Request) {
		body := mustRead(req.Body)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(body, "membersWithRole"):
			mustWrite(w, `{"data":{"node":{"membersWithRole":{"edges":[{"node":{"login":"octocat"},"role":"ADMIN"},{"node":{"login":"hubot"},"role":"MEMBER"}],"pageInfo":{"hasNextPage":false,"endCursor":""}}}}}`)
		case strings.Contains(body, "organizationBillingEmail"):
			mustWrite(w, `{"data":{"node":{"organizationBillingEmail":"billing@octo.cat"}}}`)
		default:
			mustWrite(w, `{"data":{"node":{"id":"O_kgDOCg7Zxw","databaseId":168828871,"name":"some-awesome-org","login":"some-awesome-org","description":""}}}`)
		}
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, req *http.Request) {
		t.Errorf("unexpected REST call with a token: %s %s", req.Method, req.URL.Path)
	})

	v3, _ := github.NewClient(github.WithHTTPClient(&http.Client{Transport: localRoundTripper{handler: mux}}))
	meta := &Owner{v3client: v3, v4client: newTestGraphQLClient(mux), maxPerPage: 100}

	data := schema.TestResourceDataRaw(t, resourceGithubEnterpriseOrganization().Schema, map[string]any{
		"enterprise_id": "E_kgDNAbc",
		"name":          "some-awesome-org",
		"billing_email": "old@octo.cat",
		"admin_logins":  []any{"old"},
	})
	data.SetId("O_kgDOCg7Zxw")

	if diags := resourceGithubEnterpriseOrganizationRead(context.Background(), data, meta); len(diags) != 0 {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}

	if got, want := data.Get("billing_email").(string), "billing@octo.cat"; got != want {
		t.Errorf("billing_email = %q, want %q", got, want)
	}
	if got := data.Get("admin_logins").(*schema.Set).List(); len(got) != 1 || got[0] != "octocat" {
		t.Errorf("admin_logins = %v, want [octocat]", got)
	}
}

// fakeAppSource routes every client to the same test server; the test server tells the calls apart by
// the Authorization header the fake sets per installation.
type fakeAppSource struct {
	handler   http.Handler
	forgotten []string
}

func (s *fakeAppSource) ForgetOwner(owner string) {
	s.forgotten = append(s.forgotten, owner)
}

func (s *fakeAppSource) client(auth string) *http.Client {
	return &http.Client{Transport: authRoundTripper{auth: auth, next: localRoundTripper{handler: s.handler}}}
}

func (s *fakeAppSource) RESTClient() (*github.Client, error) {
	return github.NewClient(github.WithHTTPClient(s.client("app")))
}

func (s *fakeAppSource) OwnerRESTClient(_ context.Context, owner string) (*github.Client, error) {
	return github.NewClient(github.WithHTTPClient(s.client("org:" + owner)))
}

func (s *fakeAppSource) GraphQLClient() (*githubv4.Client, error) {
	return githubv4.NewClient(s.client("app")), nil
}

func (s *fakeAppSource) OwnerGraphQLClient(_ context.Context, owner string) (*githubv4.Client, error) {
	return githubv4.NewClient(s.client("org:" + owner)), nil
}

type authRoundTripper struct {
	auth string
	next http.RoundTripper
}

func (rt authRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	req.Header.Set("X-Test-Auth", rt.auth)
	return rt.next.RoundTrip(req)
}

// With an enterprise-installed GitHub App the organization is created through the enterprise
// installation, the app is then installed on the new organization, and organization-level calls use
// that installation.
func TestResourceGithubEnterpriseOrganizationCreateWithEnterpriseAppInstallation(t *testing.T) {
	t.Parallel()

	var calls []string
	mux := http.NewServeMux()
	mux.HandleFunc("/graphql", func(w http.ResponseWriter, req *http.Request) {
		body := mustRead(req.Body)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(body, "createEnterpriseOrganization"):
			calls = append(calls, "create:"+req.Header.Get("X-Test-Auth"))
			mustWrite(w, `{"data":{"createEnterpriseOrganization":{"organization":{"id":"O_kgDOCg7Zxw","databaseId":1}}}}`)
		case strings.Contains(body, "Enterprise"):
			calls = append(calls, "slug:"+req.Header.Get("X-Test-Auth"))
			mustWrite(w, `{"data":{"node":{"slug":"octo-enterprise"}}}`)
		default:
			t.Errorf("unexpected GraphQL call: %s", body)
		}
	})
	mux.HandleFunc("/app", func(w http.ResponseWriter, req *http.Request) {
		calls = append(calls, "app:"+req.Header.Get("X-Test-Auth"))
		mustWrite(w, `{"id":1,"slug":"octo-app","client_id":"Iv1.abc"}`)
	})
	installed := false
	mux.HandleFunc("/orgs/some-awesome-org/installation", func(w http.ResponseWriter, req *http.Request) {
		calls = append(calls, "lookup:"+req.Header.Get("X-Test-Auth"))
		if !installed {
			w.WriteHeader(http.StatusNotFound)
			mustWrite(w, `{"message":"Not Found"}`)
			return
		}
		mustWrite(w, `{"id":42}`)
	})
	mux.HandleFunc("/enterprises/octo-enterprise/apps/organizations/some-awesome-org/installations", func(w http.ResponseWriter, req *http.Request) {
		body := mustRead(req.Body)
		if req.Method != http.MethodPost || !strings.Contains(body, `"client_id":"Iv1.abc"`) || !strings.Contains(body, `"repository_selection":"all"`) {
			t.Errorf("unexpected install call: %s %s", req.Method, body)
		}
		calls = append(calls, "install:"+req.Header.Get("X-Test-Auth"))
		installed = true
		mustWrite(w, `{"id":42}`)
	})
	mux.HandleFunc("/orgs/some-awesome-org", func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodPatch {
			t.Errorf("unexpected org call: %s", req.Method)
		}
		calls = append(calls, "edit:"+req.Header.Get("X-Test-Auth"))
		mustWrite(w, `{"login":"some-awesome-org"}`)
	})

	enterprise := &fakeAppSource{handler: mux}
	enterpriseV3, _ := enterprise.OwnerRESTClient(context.Background(), "enterprise")
	enterpriseV4, _ := enterprise.OwnerGraphQLClient(context.Background(), "enterprise")
	meta := &Owner{v3client: enterpriseV3, v4client: enterpriseV4, appSource: enterprise}

	data := schema.TestResourceDataRaw(t, resourceGithubEnterpriseOrganization().Schema, map[string]any{
		"enterprise_id": "E_kgDNAbc",
		"name":          "some-awesome-org",
		"description":   "Created with terraform",
		"billing_email": "octocat@octo.cat",
		"admin_logins":  []any{"octocat"},
	})

	if diags := resourceGithubEnterpriseOrganizationCreate(context.Background(), data, meta); diags.HasError() {
		t.Fatalf("unexpected error: %v", diags)
	}

	want := []string{"create:org:enterprise", "lookup:app", "app:app", "slug:org:enterprise", "install:org:enterprise", "lookup:app", "edit:org:some-awesome-org"}
	if strings.Join(calls, ",") != strings.Join(want, ",") {
		t.Errorf("calls = %v, want %v", calls, want)
	}
	if got := data.Get("app_installation_id").(int); got != 42 {
		t.Errorf("app_installation_id = %d, want 42", got)
	}
	if data.Get("app_setup_pending").(bool) {
		t.Errorf("app_setup_pending = true, want false")
	}
}

// newEnterpriseAppMeta returns provider meta that authenticates as an enterprise installation of a fake app.
func newEnterpriseAppMeta(handler http.Handler) (*Owner, *fakeAppSource) {
	source := &fakeAppSource{handler: handler}
	v3, _ := source.OwnerRESTClient(context.Background(), "enterprise")
	v4, _ := source.OwnerGraphQLClient(context.Background(), "enterprise")
	return &Owner{v3client: v3, v4client: v4, appSource: source, maxPerPage: 100}, source
}

// An organization that already has the app installed must not get a second install request.
func TestEnsureAppOnOrganizationSkipsExistingInstallation(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/orgs/some-awesome-org/installation", func(w http.ResponseWriter, req *http.Request) {
		mustWrite(w, `{"id":42}`)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, req *http.Request) {
		t.Errorf("unexpected call: %s %s", req.Method, req.URL.Path)
	})

	meta, source := newEnterpriseAppMeta(mux)

	if _, err := ensureAppOnOrganization(context.Background(), meta, "E_kgDNAbc", "some-awesome-org", defaultInstallationPoll); err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	if len(source.forgotten) != 0 {
		t.Errorf("forgotten = %v, want none", source.forgotten)
	}
}

// newInstallHandler serves the calls to install the app on some-awesome-org. The installation becomes
// visible after visibleAfter lookups that follow the install request.
func newInstallHandler(t *testing.T, visibleAfter int) (*http.ServeMux, *[]string) {
	t.Helper()

	var calls []string
	installed := false
	lookupsAfterInstall := 0
	mux := http.NewServeMux()
	mux.HandleFunc("/graphql", func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mustWrite(w, `{"data":{"node":{"slug":"octo-enterprise"}}}`)
	})
	mux.HandleFunc("/app", func(w http.ResponseWriter, req *http.Request) {
		mustWrite(w, `{"id":1,"slug":"octo-app","client_id":"Iv1.abc"}`)
	})
	mux.HandleFunc("/orgs/some-awesome-org/installation", func(w http.ResponseWriter, req *http.Request) {
		calls = append(calls, "lookup")
		if installed {
			lookupsAfterInstall++
		}
		if !installed || lookupsAfterInstall < visibleAfter {
			w.WriteHeader(http.StatusNotFound)
			mustWrite(w, `{"message":"Not Found"}`)
			return
		}
		mustWrite(w, `{"id":42}`)
	})
	mux.HandleFunc("/enterprises/octo-enterprise/apps/organizations/some-awesome-org/installations", func(w http.ResponseWriter, req *http.Request) {
		calls = append(calls, "install")
		installed = true
		mustWrite(w, `{"id":42}`)
	})
	return mux, &calls
}

// A new installation can take a moment to become visible; ensureAppOnOrganization waits for it.
func TestEnsureAppOnOrganizationWaitsForInstallation(t *testing.T) {
	t.Parallel()

	mux, calls := newInstallHandler(t, 3)
	meta, source := newEnterpriseAppMeta(mux)

	id, err := ensureAppOnOrganization(context.Background(), meta, "E_kgDNAbc", "some-awesome-org", installationPoll{interval: time.Millisecond, attempts: 5})
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	if id != 42 {
		t.Errorf("id = %d, want 42", id)
	}
	if got, want := strings.Join(*calls, ","), "lookup,install,lookup,lookup,lookup"; got != want {
		t.Errorf("calls = %s, want %s", got, want)
	}
	if strings.Join(source.forgotten, ",") != "some-awesome-org" {
		t.Errorf("forgotten = %v, want [some-awesome-org]", source.forgotten)
	}
}

// When the installation does not become visible in time, ensureAppOnOrganization gives up with an error.
func TestEnsureAppOnOrganizationGivesUp(t *testing.T) {
	t.Parallel()

	mux, _ := newInstallHandler(t, 10)
	meta, _ := newEnterpriseAppMeta(mux)

	_, err := ensureAppOnOrganization(context.Background(), meta, "E_kgDNAbc", "some-awesome-org", installationPoll{interval: time.Millisecond, attempts: 2})
	if err == nil || !strings.Contains(err.Error(), "could not be resolved yet") {
		t.Fatalf("expected timeout error, got %v", err)
	}
}

// An enterprise_id that is not an enterprise must fail with a clear error, not with an install call
// for an empty enterprise slug.
func TestGetEnterpriseSlugRejectsNonEnterprise(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/graphql", func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mustWrite(w, `{"data":{"node":{}}}`)
	})

	_, err := getEnterpriseSlug(context.Background(), newTestGraphQLClient(mux), "O_kgDOCg7Zxw")
	if err == nil || !strings.Contains(err.Error(), "could not resolve enterprise_id") {
		t.Fatalf("expected enterprise_id error, got %v", err)
	}
}

// When the app cannot be installed on the created organization, Create must not fail: a failed Create
// taints the resource and the next apply would delete the organization.
func TestResourceGithubEnterpriseOrganizationCreateKeepsOrganizationWhenInstallFails(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/graphql", func(w http.ResponseWriter, req *http.Request) {
		body := mustRead(req.Body)
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(body, "createEnterpriseOrganization") {
			mustWrite(w, `{"data":{"createEnterpriseOrganization":{"organization":{"id":"O_kgDOCg7Zxw","databaseId":1}}}}`)
			return
		}
		mustWrite(w, `{"data":{"node":{"slug":"octo-enterprise"}}}`)
	})
	mux.HandleFunc("/orgs/some-awesome-org/installation", func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		mustWrite(w, `{"message":"Not Found"}`)
	})
	mux.HandleFunc("/app", func(w http.ResponseWriter, req *http.Request) {
		mustWrite(w, `{"id":1,"slug":"octo-app","client_id":"Iv1.abc"}`)
	})
	mux.HandleFunc("/enterprises/octo-enterprise/apps/organizations/some-awesome-org/installations", func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		mustWrite(w, `{"message":"Resource not accessible by integration"}`)
	})

	meta, _ := newEnterpriseAppMeta(mux)

	data := schema.TestResourceDataRaw(t, resourceGithubEnterpriseOrganization().Schema, map[string]any{
		"enterprise_id": "E_kgDNAbc",
		"name":          "some-awesome-org",
		"description":   "Created with terraform",
		"billing_email": "octocat@octo.cat",
		"admin_logins":  []any{"octocat"},
	})

	diags := resourceGithubEnterpriseOrganizationCreate(context.Background(), data, meta)
	if diags.HasError() {
		t.Fatalf("unexpected error: %v", diags)
	}
	if len(diags) != 1 || diags[0].Severity != diag.Warning {
		t.Errorf("diags = %v, want one warning", diags)
	}
	if data.Id() != "O_kgDOCg7Zxw" {
		t.Errorf("id = %q, want O_kgDOCg7Zxw", data.Id())
	}
	if !data.Get("app_setup_pending").(bool) {
		t.Errorf("app_setup_pending = false, want true")
	}
	if got := data.Get("billing_email").(string); got != "octocat@octo.cat" {
		t.Errorf("billing_email = %q, want it unchanged", got)
	}
}

// With a GitHub App, Read gets the organization through the enterprise installation and the organization-level
// fields through the installation on the organization, with the billing email from REST.
func TestResourceGithubEnterpriseOrganizationReadWithAppInstallation(t *testing.T) {
	t.Parallel()

	var calls []string
	mux := http.NewServeMux()
	mux.HandleFunc("/graphql", func(w http.ResponseWriter, req *http.Request) {
		body := mustRead(req.Body)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(body, "membersWithRole"):
			calls = append(calls, "members:"+req.Header.Get("X-Test-Auth"))
			mustWrite(w, `{"data":{"node":{"membersWithRole":{"edges":[{"node":{"login":"octocat"},"role":"ADMIN"}],"pageInfo":{"hasNextPage":false,"endCursor":""}}}}}`)
		case strings.Contains(body, "organizationBillingEmail"):
			t.Errorf("unexpected GraphQL billing email query with a GitHub App")
		default:
			calls = append(calls, "node:"+req.Header.Get("X-Test-Auth"))
			mustWrite(w, `{"data":{"node":{"id":"O_kgDOCg7Zxw","databaseId":168828871,"name":"some-awesome-org","login":"some-awesome-org","description":""}}}`)
		}
	})
	mux.HandleFunc("/orgs/some-awesome-org/installation", func(w http.ResponseWriter, req *http.Request) {
		calls = append(calls, "lookup:"+req.Header.Get("X-Test-Auth"))
		mustWrite(w, `{"id":42}`)
	})
	mux.HandleFunc("/orgs/some-awesome-org", func(w http.ResponseWriter, req *http.Request) {
		calls = append(calls, "billing:"+req.Header.Get("X-Test-Auth"))
		mustWrite(w, `{"login":"some-awesome-org","billing_email":"billing@octo.cat"}`)
	})

	meta, _ := newEnterpriseAppMeta(mux)

	data := schema.TestResourceDataRaw(t, resourceGithubEnterpriseOrganization().Schema, map[string]any{
		"enterprise_id": "E_kgDNAbc",
		"name":          "some-awesome-org",
		"billing_email": "old@octo.cat",
		"admin_logins":  []any{"old"},
	})
	data.SetId("O_kgDOCg7Zxw")

	if diags := resourceGithubEnterpriseOrganizationRead(context.Background(), data, meta); len(diags) != 0 {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}

	want := "node:org:enterprise,lookup:app,members:org:some-awesome-org,billing:org:some-awesome-org"
	if got := strings.Join(calls, ","); got != want {
		t.Errorf("calls = %s, want %s", got, want)
	}
	if got, want := data.Get("billing_email").(string), "billing@octo.cat"; got != want {
		t.Errorf("billing_email = %q, want %q", got, want)
	}
	if got := data.Get("admin_logins").(*schema.Set).List(); len(got) != 1 || got[0] != "octocat" {
		t.Errorf("admin_logins = %v, want [octocat]", got)
	}
	if got := data.Get("app_installation_id").(int); got != 42 {
		t.Errorf("app_installation_id = %d, want 42", got)
	}
}

// When GitHub leaves the billing email out, Read fails with the cause instead of planning a change to an
// empty value on every run.
func TestResourceGithubEnterpriseOrganizationReadFailsWithoutBillingEmail(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/graphql", func(w http.ResponseWriter, req *http.Request) {
		body := mustRead(req.Body)
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(body, "membersWithRole") {
			mustWrite(w, `{"data":{"node":{"membersWithRole":{"edges":[],"pageInfo":{"hasNextPage":false,"endCursor":""}}}}}`)
			return
		}
		mustWrite(w, `{"data":{"node":{"id":"O_kgDOCg7Zxw","databaseId":168828871,"name":"some-awesome-org","login":"some-awesome-org","description":""}}}`)
	})
	mux.HandleFunc("/orgs/some-awesome-org/installation", func(w http.ResponseWriter, req *http.Request) {
		mustWrite(w, `{"id":42}`)
	})
	mux.HandleFunc("/orgs/some-awesome-org", func(w http.ResponseWriter, req *http.Request) {
		mustWrite(w, `{"login":"some-awesome-org"}`)
	})

	meta, _ := newEnterpriseAppMeta(mux)
	data := schema.TestResourceDataRaw(t, resourceGithubEnterpriseOrganization().Schema, map[string]any{
		"enterprise_id": "E_kgDNAbc",
		"name":          "some-awesome-org",
		"billing_email": "octocat@octo.cat",
	})
	data.SetId("O_kgDOCg7Zxw")

	diags := resourceGithubEnterpriseOrganizationRead(context.Background(), data, meta)
	if !diags.HasError() || !strings.Contains(diags[0].Summary, "did not return the billing email") {
		t.Fatalf("expected missing billing email error, got %v", diags)
	}
}

// suspendedInstallation serves a suspended installation of the app on some-awesome-org.
func suspendedInstallation(w http.ResponseWriter, _ *http.Request) {
	mustWrite(w, `{"id":42,"suspended_at":"2026-11-01T00:00:00Z"}`)
}

// A suspended installation is treated like a missing one in Read: a warning, and the organization-level
// fields are kept.
func TestResourceGithubEnterpriseOrganizationReadWithSuspendedInstallationWarns(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/graphql", func(w http.ResponseWriter, req *http.Request) {
		body := mustRead(req.Body)
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(body, "membersWithRole") {
			t.Errorf("unexpected members query")
		}
		mustWrite(w, `{"data":{"node":{"id":"O_kgDOCg7Zxw","databaseId":168828871,"name":"some-awesome-org","login":"some-awesome-org","description":""}}}`)
	})
	mux.HandleFunc("/orgs/some-awesome-org/installation", suspendedInstallation)

	meta, _ := newEnterpriseAppMeta(mux)
	data := schema.TestResourceDataRaw(t, resourceGithubEnterpriseOrganization().Schema, map[string]any{
		"enterprise_id": "E_kgDNAbc",
		"name":          "some-awesome-org",
		"billing_email": "octocat@octo.cat",
	})
	data.SetId("O_kgDOCg7Zxw")

	diags := resourceGithubEnterpriseOrganizationRead(context.Background(), data, meta)
	if diags.HasError() || len(diags) != 1 || !strings.Contains(diags[0].Summary, "suspended") {
		t.Fatalf("expected one suspended warning, got %v", diags)
	}
	if got := data.Get("billing_email").(string); got != "octocat@octo.cat" {
		t.Errorf("billing_email = %q, want it kept", got)
	}
}

// The resource never unsuspends an installation: the install request would do that, so it is not sent.
func TestEnsureAppOnOrganizationDoesNotUnsuspend(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/orgs/some-awesome-org/installation", suspendedInstallation)
	mux.HandleFunc("/", func(w http.ResponseWriter, req *http.Request) {
		t.Errorf("unexpected call: %s %s", req.Method, req.URL.Path)
	})

	meta, _ := newEnterpriseAppMeta(mux)

	_, err := ensureAppOnOrganization(context.Background(), meta, "E_kgDNAbc", "some-awesome-org", defaultInstallationPoll)
	if err == nil || !strings.Contains(err.Error(), "is suspended") {
		t.Fatalf("expected suspended error, got %v", err)
	}
}

// With a token, a description that cannot be set after the organization was created must not taint it:
// the next apply would delete and recreate the organization.
func TestResourceGithubEnterpriseOrganizationCreateKeepsOrganizationWhenDescriptionFails(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/graphql", func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mustWrite(w, `{"data":{"createEnterpriseOrganization":{"organization":{"id":"O_kgDOCg7Zxw","databaseId":1}}}}`)
	})
	mux.HandleFunc("/orgs/some-awesome-org", func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		mustWrite(w, `{"message":"boom"}`)
	})

	v3, _ := github.NewClient(github.WithHTTPClient(&http.Client{Transport: localRoundTripper{handler: mux}}))
	meta := &Owner{v3client: v3, v4client: newTestGraphQLClient(mux)}

	data := schema.TestResourceDataRaw(t, resourceGithubEnterpriseOrganization().Schema, map[string]any{
		"enterprise_id": "E_kgDNAbc",
		"name":          "some-awesome-org",
		"description":   "Created with terraform",
		"billing_email": "octocat@octo.cat",
		"admin_logins":  []any{"octocat"},
	})

	diags := resourceGithubEnterpriseOrganizationCreate(context.Background(), data, meta)
	if diags.HasError() || len(diags) != 1 || diags[0].Severity != diag.Warning {
		t.Fatalf("diags = %v, want one warning", diags)
	}
	if data.Id() != "O_kgDOCg7Zxw" {
		t.Errorf("id = %q, want O_kgDOCg7Zxw", data.Id())
	}
	if got := data.Get("description").(string); got != "" {
		t.Errorf("description = %q, want it cleared so the next plan retries", got)
	}
}

// Without an app installation on the organization, Read keeps the organization-level fields from state
// and warns.
func TestResourceGithubEnterpriseOrganizationReadWithoutAppInstallationKeepsState(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/graphql", func(w http.ResponseWriter, req *http.Request) {
		body := mustRead(req.Body)
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(body, "membersWithRole") {
			t.Errorf("unexpected members query")
		}
		mustWrite(w, `{"data":{"node":{"id":"O_kgDOCg7Zxw","databaseId":168828871,"name":"some-awesome-org","login":"some-awesome-org","description":""}}}`)
	})
	mux.HandleFunc("/orgs/some-awesome-org/installation", func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		mustWrite(w, `{"message":"Not Found"}`)
	})

	meta, _ := newEnterpriseAppMeta(mux)

	data := schema.TestResourceDataRaw(t, resourceGithubEnterpriseOrganization().Schema, map[string]any{
		"enterprise_id": "E_kgDNAbc",
		"name":          "some-awesome-org",
		"billing_email": "octocat@octo.cat",
		"admin_logins":  []any{"octocat"},
	})
	data.SetId("O_kgDOCg7Zxw")
	_ = data.Set("app_installation_id", 42)

	diags := resourceGithubEnterpriseOrganizationRead(context.Background(), data, meta)
	if diags.HasError() {
		t.Fatalf("unexpected error: %v", diags)
	}
	if len(diags) != 1 || diags[0].Severity != diag.Warning || !strings.Contains(diags[0].Summary, "not installed") {
		t.Errorf("diags = %v, want one not installed warning", diags)
	}
	if got := data.Get("billing_email").(string); got != "octocat@octo.cat" {
		t.Errorf("billing_email = %q, want it kept", got)
	}
	if got := data.Get("app_installation_id").(int); got != 0 {
		t.Errorf("app_installation_id = %d, want 0", got)
	}
}

// Deleting the organization drops the cached installation clients, so a replacement with the same name
// in the same run gets a fresh installation lookup.
func TestResourceGithubEnterpriseOrganizationDeleteForgetsInstallation(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/orgs/some-awesome-org/installation", func(w http.ResponseWriter, req *http.Request) {
		mustWrite(w, `{"id":42}`)
	})
	mux.HandleFunc("/orgs/some-awesome-org", func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodDelete {
			t.Errorf("unexpected org call: %s", req.Method)
		}
		w.WriteHeader(http.StatusAccepted)
	})

	meta, source := newEnterpriseAppMeta(mux)

	data := schema.TestResourceDataRaw(t, resourceGithubEnterpriseOrganization().Schema, map[string]any{
		"enterprise_id": "E_kgDNAbc",
		"name":          "some-awesome-org",
		"billing_email": "octocat@octo.cat",
	})
	data.SetId("O_kgDOCg7Zxw")

	if diags := resourceGithubEnterpriseOrganizationDelete(context.Background(), data, meta); diags.HasError() {
		t.Fatalf("unexpected error: %v", diags)
	}
	if strings.Join(source.forgotten, ",") != "some-awesome-org" {
		t.Errorf("forgotten = %v, want [some-awesome-org]", source.forgotten)
	}
}

// An organization this resource created but could not set up the app on can still be destroyed: Delete
// installs the app first, because the app can only delete the organization through that installation.
func TestResourceGithubEnterpriseOrganizationDeleteFinishesPendingSetup(t *testing.T) {
	t.Parallel()

	mux, calls := newInstallHandler(t, 0)
	mux.HandleFunc("/orgs/some-awesome-org", func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodDelete || req.Header.Get("X-Test-Auth") != "org:some-awesome-org" {
			t.Errorf("unexpected org call: %s with %s", req.Method, req.Header.Get("X-Test-Auth"))
		}
		*calls = append(*calls, "delete")
		w.WriteHeader(http.StatusAccepted)
	})

	meta, _ := newEnterpriseAppMeta(mux)

	data := schema.TestResourceDataRaw(t, resourceGithubEnterpriseOrganization().Schema, map[string]any{
		"enterprise_id": "E_kgDNAbc",
		"name":          "some-awesome-org",
		"billing_email": "octocat@octo.cat",
	})
	data.SetId("O_kgDOCg7Zxw")
	_ = data.Set("app_setup_pending", true)

	if diags := resourceGithubEnterpriseOrganizationDelete(context.Background(), data, meta); diags.HasError() {
		t.Fatalf("unexpected error: %v", diags)
	}
	if got, want := strings.Join(*calls, ","), "lookup,install,lookup,delete"; got != want {
		t.Errorf("calls = %s, want %s", got, want)
	}
}

// Delete never installs the app on an organization this resource did not create.
func TestResourceGithubEnterpriseOrganizationDeleteRequiresAppInstallation(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/orgs/some-awesome-org/installation", func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		mustWrite(w, `{"message":"Not Found"}`)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, req *http.Request) {
		t.Errorf("unexpected call: %s %s", req.Method, req.URL.Path)
	})

	meta, _ := newEnterpriseAppMeta(mux)

	data := schema.TestResourceDataRaw(t, resourceGithubEnterpriseOrganization().Schema, map[string]any{
		"enterprise_id": "E_kgDNAbc",
		"name":          "some-awesome-org",
		"billing_email": "octocat@octo.cat",
	})
	data.SetId("O_kgDOCg7Zxw")

	diags := resourceGithubEnterpriseOrganizationDelete(context.Background(), data, meta)
	if !diags.HasError() || !strings.Contains(diags[0].Summary, "not installed on organization") {
		t.Fatalf("expected not installed error, got %v", diags)
	}
}

// The enterprise organizations query is a search; the exact login can be on a later page.
func TestGetEnterpriseOrganizationIdMatchesLoginExactly(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/graphql", func(w http.ResponseWriter, req *http.Request) {
		body := mustRead(req.Body)
		w.Header().Set("Content-Type", "application/json")
		if !strings.Contains(body, `"cursor":"page2"`) {
			mustWrite(w, `{"data":{"enterprise":{"organizations":{"nodes":[{"id":"O_other","login":"foo-bar"}],"pageInfo":{"hasNextPage":true,"endCursor":"page2"}}}}}`)
			return
		}
		mustWrite(w, `{"data":{"enterprise":{"organizations":{"nodes":[{"id":"O_foo","login":"foo"}],"pageInfo":{"hasNextPage":false,"endCursor":""}}}}}`)
	})

	got, err := getEnterpriseOrganizationId(context.Background(), newTestGraphQLClient(mux), "octo-enterprise", "foo")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	if got != "O_foo" {
		t.Errorf("id = %q, want O_foo", got)
	}
}

// When both lookups fail, the import error contains both causes.
func TestResourceGithubEnterpriseOrganizationImportReportsBothLookupErrors(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/graphql", func(w http.ResponseWriter, req *http.Request) {
		body := mustRead(req.Body)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(body, "organizations("):
			mustWrite(w, `{"data":null,"errors":[{"message":"enterprise lookup failed"}]}`)
		case strings.Contains(body, "organization("):
			mustWrite(w, `{"data":null,"errors":[{"message":"organization lookup failed"}]}`)
		default:
			mustWrite(w, `{"data":{"enterprise":{"id":"E_kgDNAbc"}}}`)
		}
	})

	meta := &Owner{v4client: newTestGraphQLClient(mux)}
	data := schema.TestResourceDataRaw(t, resourceGithubEnterpriseOrganization().Schema, map[string]any{})
	data.SetId("octo-enterprise/foo")

	_, err := resourceGithubEnterpriseOrganizationImport(context.Background(), data, meta)
	if err == nil || !strings.Contains(err.Error(), "organization lookup failed") || !strings.Contains(err.Error(), "enterprise lookup failed") {
		t.Fatalf("expected both lookup errors, got %v", err)
	}
}

func newUpdateTestData(t *testing.T, setupPending bool) *schema.ResourceData {
	t.Helper()
	state, diff := newUpdateTestDiff(t, setupPending)
	data, err := schema.InternalMap(resourceGithubEnterpriseOrganization().Schema).Data(state, diff)
	if err != nil {
		t.Fatalf("data: %s", err)
	}
	return data
}

// newUpdateTestDiff returns the state of an organization without a description and a plan that sets one.
func newUpdateTestDiff(t *testing.T, setupPending bool) (*terraform.InstanceState, *terraform.InstanceDiff) {
	t.Helper()
	r := resourceGithubEnterpriseOrganization()
	state := &terraform.InstanceState{ID: "O_kgDOCg7Zxw", Attributes: map[string]string{
		"id":                "O_kgDOCg7Zxw",
		"enterprise_id":     "E_kgDNAbc",
		"name":              "some-awesome-org",
		"billing_email":     "octocat@octo.cat",
		"admin_logins.#":    "0",
		"app_setup_pending": fmt.Sprintf("%t", setupPending),
	}}
	config := terraform.NewResourceConfigRaw(map[string]any{
		"enterprise_id": "E_kgDNAbc",
		"name":          "some-awesome-org",
		"description":   "Created with terraform",
		"billing_email": "octocat@octo.cat",
	})
	diff, err := r.SimpleDiff(context.Background(), state, config, nil)
	if err != nil {
		t.Fatalf("diff: %s", err)
	}
	return state, diff
}

// newAdminUpdateData returns resource data for an Update that adds octocat to admin_logins.
func newAdminUpdateData(t *testing.T) *schema.ResourceData {
	t.Helper()
	r := resourceGithubEnterpriseOrganization()
	state := &terraform.InstanceState{ID: "O_kgDOCg7Zxw", Attributes: map[string]string{
		"id":             "O_kgDOCg7Zxw",
		"enterprise_id":  "E_kgDNAbc",
		"name":           "some-awesome-org",
		"billing_email":  "octocat@octo.cat",
		"admin_logins.#": "0",
	}}
	config := terraform.NewResourceConfigRaw(map[string]any{
		"enterprise_id": "E_kgDNAbc",
		"name":          "some-awesome-org",
		"billing_email": "octocat@octo.cat",
		"admin_logins":  []any{"octocat"},
	})
	diff, err := r.SimpleDiff(context.Background(), state, config, nil)
	if err != nil {
		t.Fatalf("diff: %s", err)
	}
	data, err := schema.InternalMap(r.Schema).Data(state, diff)
	if err != nil {
		t.Fatalf("data: %s", err)
	}
	return data
}

// A GitHub App adds owners through its installation on the organization: GitHub does not document the
// enterprise mutation addEnterpriseOrganizationMember as available to GitHub Apps.
func TestResourceGithubEnterpriseOrganizationUpdateAddsOwnerThroughOrganizationWithApp(t *testing.T) {
	t.Parallel()

	var calls []string
	mux := http.NewServeMux()
	mux.HandleFunc("/orgs/some-awesome-org/installation", func(w http.ResponseWriter, req *http.Request) {
		mustWrite(w, `{"id":42}`)
	})
	mux.HandleFunc("/orgs/some-awesome-org/memberships/octocat", func(w http.ResponseWriter, req *http.Request) {
		body := mustRead(req.Body)
		if req.Method != http.MethodPut || !strings.Contains(body, `"role":"admin"`) {
			t.Errorf("unexpected membership call: %s %s", req.Method, body)
		}
		calls = append(calls, "membership:"+req.Header.Get("X-Test-Auth"))
		mustWrite(w, `{"state":"active","role":"admin"}`)
	})
	mux.HandleFunc("/graphql", func(w http.ResponseWriter, req *http.Request) {
		t.Errorf("unexpected GraphQL call: %s", mustRead(req.Body))
	})

	meta, _ := newEnterpriseAppMeta(mux)

	if diags := resourceGithubEnterpriseOrganizationUpdate(context.Background(), newAdminUpdateData(t), meta); diags.HasError() {
		t.Fatalf("unexpected error: %v", diags)
	}
	if got, want := strings.Join(calls, ","), "membership:org:some-awesome-org"; got != want {
		t.Errorf("calls = %s, want %s", got, want)
	}
}

// With a token, owners are still added with the enterprise mutation.
func TestResourceGithubEnterpriseOrganizationUpdateAddsOwnerThroughEnterpriseWithToken(t *testing.T) {
	t.Parallel()

	var calls []string
	mux := http.NewServeMux()
	mux.HandleFunc("/graphql", func(w http.ResponseWriter, req *http.Request) {
		body := mustRead(req.Body)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(body, "addEnterpriseOrganizationMember"):
			if !strings.Contains(body, `"userIds":["U_octocat"]`) || !strings.Contains(body, `"role":"ADMIN"`) {
				t.Errorf("unexpected mutation input: %s", body)
			}
			calls = append(calls, "mutation")
			mustWrite(w, `{"data":{"addEnterpriseOrganizationMember":{"clientMutationId":""}}}`)
		case strings.Contains(body, "user(login"):
			mustWrite(w, `{"data":{"user":{"id":"U_octocat"}}}`)
		default:
			t.Errorf("unexpected GraphQL call: %s", body)
		}
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, req *http.Request) {
		t.Errorf("unexpected REST call with a token: %s %s", req.Method, req.URL.Path)
	})

	v3, _ := github.NewClient(github.WithHTTPClient(&http.Client{Transport: localRoundTripper{handler: mux}}))
	meta := &Owner{v3client: v3, v4client: newTestGraphQLClient(mux), maxPerPage: 100}

	if diags := resourceGithubEnterpriseOrganizationUpdate(context.Background(), newAdminUpdateData(t), meta); diags.HasError() {
		t.Fatalf("unexpected error: %v", diags)
	}
	if got, want := strings.Join(calls, ","), "mutation"; got != want {
		t.Errorf("calls = %s, want %s", got, want)
	}
}

// When Update fails before it changed anything, the state that Terraform stores must be the previous state.
// By default the SDK stores the planned values on error, which would drop app_setup_pending and record a
// description that was never set.
func TestResourceGithubEnterpriseOrganizationUpdateErrorKeepsPreviousState(t *testing.T) {
	t.Parallel()

	notInstalled := func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		mustWrite(w, `{"message":"Not Found"}`)
	}
	failingApp := func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		mustWrite(w, `{"message":"boom"}`)
	}

	for _, pending := range []bool{true, false} {
		t.Run(fmt.Sprintf("app_setup_pending=%t", pending), func(t *testing.T) {
			t.Parallel()

			mux := http.NewServeMux()
			mux.HandleFunc("/orgs/some-awesome-org/installation", notInstalled)
			mux.HandleFunc("/app", failingApp)
			meta, _ := newEnterpriseAppMeta(mux)

			state, diff := newUpdateTestDiff(t, pending)
			newState, diags := resourceGithubEnterpriseOrganization().Apply(context.Background(), state, diff, meta)
			if !diags.HasError() {
				t.Fatalf("expected an error")
			}
			if got, want := newState.Attributes["app_setup_pending"], fmt.Sprintf("%t", pending); got != want {
				t.Errorf("app_setup_pending = %q, want %q", got, want)
			}
			if got := newState.Attributes["description"]; got != "" {
				t.Errorf("description = %q, want it unchanged", got)
			}
		})
	}
}

// A pending setup is planned as a change even when the configuration did not change.
func TestResourceGithubEnterpriseOrganizationPlansPendingAppSetup(t *testing.T) {
	t.Parallel()

	r := resourceGithubEnterpriseOrganization()
	state := &terraform.InstanceState{ID: "O_kgDOCg7Zxw", Attributes: map[string]string{
		"id":                "O_kgDOCg7Zxw",
		"enterprise_id":     "E_kgDNAbc",
		"name":              "some-awesome-org",
		"billing_email":     "octocat@octo.cat",
		"admin_logins.#":    "0",
		"app_setup_pending": "true",
		// Read sets an empty list (see TestResourceGithubEnterpriseOrganizationReadSetsEmptyPendingApps).
		"additional_app_slugs_pending.#": "0",
	}}
	config := terraform.NewResourceConfigRaw(map[string]any{
		"enterprise_id": "E_kgDNAbc",
		"name":          "some-awesome-org",
		"billing_email": "octocat@octo.cat",
	})

	diff, err := r.SimpleDiff(context.Background(), state, config, nil)
	if err != nil {
		t.Fatalf("diff: %s", err)
	}
	if diff == nil || diff.Attributes["app_setup_pending"] == nil || diff.Attributes["app_setup_pending"].New != "false" {
		t.Fatalf("expected app_setup_pending to be planned to false, got %v", diff)
	}

	state.Attributes["app_setup_pending"] = "false"
	diff, err = r.SimpleDiff(context.Background(), state, config, nil)
	if err != nil {
		t.Fatalf("diff: %s", err)
	}
	if diff != nil && len(diff.Attributes) != 0 {
		t.Errorf("expected no changes without a pending setup, got %v", diff.Attributes)
	}
}

// An existing organization without the app must not get it installed implicitly by Update.
func TestResourceGithubEnterpriseOrganizationUpdateDoesNotInstallOnExistingOrganization(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/orgs/some-awesome-org/installation", func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		mustWrite(w, `{"message":"Not Found"}`)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, req *http.Request) {
		t.Errorf("unexpected call: %s %s", req.Method, req.URL.Path)
	})

	meta, _ := newEnterpriseAppMeta(mux)
	data := newUpdateTestData(t, false)

	diags := resourceGithubEnterpriseOrganizationUpdate(context.Background(), data, meta)
	if !diags.HasError() || !strings.Contains(diags[0].Summary, "not installed on organization") {
		t.Fatalf("expected not installed error, got %v", diags)
	}
}

// Update fails with a clear error on a suspended installation and does not unsuspend it.
func TestResourceGithubEnterpriseOrganizationUpdateFailsOnSuspendedInstallation(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/orgs/some-awesome-org/installation", suspendedInstallation)
	mux.HandleFunc("/", func(w http.ResponseWriter, req *http.Request) {
		t.Errorf("unexpected call: %s %s", req.Method, req.URL.Path)
	})

	meta, _ := newEnterpriseAppMeta(mux)

	diags := resourceGithubEnterpriseOrganizationUpdate(context.Background(), newUpdateTestData(t, false), meta)
	if !diags.HasError() || !strings.Contains(diags[0].Summary, "is suspended") {
		t.Fatalf("expected suspended error, got %v", diags)
	}
}

// After a Create that could not set up the app, Update installs it and finishes the setup.
func TestResourceGithubEnterpriseOrganizationUpdateFinishesFailedCreate(t *testing.T) {
	t.Parallel()

	var calls []string
	installed := false
	mux := http.NewServeMux()
	mux.HandleFunc("/graphql", func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mustWrite(w, `{"data":{"node":{"slug":"octo-enterprise"}}}`)
	})
	mux.HandleFunc("/orgs/some-awesome-org/installation", func(w http.ResponseWriter, req *http.Request) {
		if !installed {
			w.WriteHeader(http.StatusNotFound)
			mustWrite(w, `{"message":"Not Found"}`)
			return
		}
		mustWrite(w, `{"id":42}`)
	})
	mux.HandleFunc("/app", func(w http.ResponseWriter, req *http.Request) {
		mustWrite(w, `{"id":1,"slug":"octo-app","client_id":"Iv1.abc"}`)
	})
	mux.HandleFunc("/enterprises/octo-enterprise/apps/organizations/some-awesome-org/installations", func(w http.ResponseWriter, req *http.Request) {
		calls = append(calls, "install")
		installed = true
		mustWrite(w, `{"id":42}`)
	})
	mux.HandleFunc("/orgs/some-awesome-org", func(w http.ResponseWriter, req *http.Request) {
		calls = append(calls, "edit:"+req.Header.Get("X-Test-Auth"))
		mustWrite(w, `{"login":"some-awesome-org"}`)
	})

	meta, _ := newEnterpriseAppMeta(mux)
	data := newUpdateTestData(t, true)

	if diags := resourceGithubEnterpriseOrganizationUpdate(context.Background(), data, meta); diags.HasError() {
		t.Fatalf("unexpected error: %v", diags)
	}
	if len(calls) < 2 || calls[0] != "install" || calls[1] != "edit:org:some-awesome-org" {
		t.Errorf("calls = %v, want install followed by edits through the organization installation", calls)
	}
	if got := data.Get("app_installation_id").(int); got != 42 {
		t.Errorf("app_installation_id = %d, want 42", got)
	}
	if data.Get("app_setup_pending").(bool) {
		t.Errorf("app_setup_pending = true, want false")
	}
}

// Importing an organization without the app fails with a clear error instead of a partial import.
func TestResourceGithubEnterpriseOrganizationImportRequiresAppInstallation(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/graphql", func(w http.ResponseWriter, req *http.Request) {
		body := mustRead(req.Body)
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(body, "organization(") {
			mustWrite(w, `{"data":{"organization":{"id":"O_kgDOCg7Zxw"}}}`)
			return
		}
		mustWrite(w, `{"data":{"enterprise":{"id":"E_kgDNAbc"}}}`)
	})
	mux.HandleFunc("/orgs/some-awesome-org/installation", func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		mustWrite(w, `{"message":"Not Found"}`)
	})

	meta, _ := newEnterpriseAppMeta(mux)
	data := schema.TestResourceDataRaw(t, resourceGithubEnterpriseOrganization().Schema, map[string]any{})
	data.SetId("octo-enterprise/some-awesome-org")

	_, err := resourceGithubEnterpriseOrganizationImport(context.Background(), data, meta)
	if err == nil || !strings.Contains(err.Error(), "not installed on organization") {
		t.Fatalf("expected not installed error, got %v", err)
	}
}

// An enterprise installation cannot resolve the organization by login, so Import falls back to the
// enterprise. It only resolves IDs; Terraform reads the resource afterwards.
func TestResourceGithubEnterpriseOrganizationImportThroughEnterprise(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/graphql", func(w http.ResponseWriter, req *http.Request) {
		body := mustRead(req.Body)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(body, "organizations("):
			mustWrite(w, `{"data":{"enterprise":{"organizations":{"nodes":[{"id":"O_kgDOCg7Zxw","login":"some-awesome-org"}],"pageInfo":{"hasNextPage":false,"endCursor":""}}}}}`)
		case strings.Contains(body, "organization("):
			mustWrite(w, `{"data":null,"errors":[{"type":"FORBIDDEN","message":"Resource not accessible by integration"}]}`)
		default:
			mustWrite(w, `{"data":{"enterprise":{"id":"E_kgDNAbc"}}}`)
		}
	})
	mux.HandleFunc("/orgs/some-awesome-org/installation", func(w http.ResponseWriter, req *http.Request) {
		mustWrite(w, `{"id":42}`)
	})

	meta, _ := newEnterpriseAppMeta(mux)
	data := schema.TestResourceDataRaw(t, resourceGithubEnterpriseOrganization().Schema, map[string]any{})
	data.SetId("octo-enterprise/some-awesome-org")

	result, err := resourceGithubEnterpriseOrganizationImport(context.Background(), data, meta)
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	if len(result) != 1 || result[0].Id() != "O_kgDOCg7Zxw" {
		t.Fatalf("id = %v, want O_kgDOCg7Zxw", result)
	}
	if got := result[0].Get("enterprise_id").(string); got != "E_kgDNAbc" {
		t.Errorf("enterprise_id = %q, want E_kgDNAbc", got)
	}
	if got := result[0].Get("name").(string); got != "some-awesome-org" {
		t.Errorf("name = %q, want some-awesome-org", got)
	}
}

// A login that is removed from admin_logins loses the owner role, but stays a member of the organization,
// also when the user is in no team. The resource never removes a membership.
func TestRemoveUsersDemotesOwnerToMember(t *testing.T) {
	t.Parallel()

	var calls []string
	mux := http.NewServeMux()
	mux.HandleFunc("/orgs/some-awesome-org/memberships/hubot", func(w http.ResponseWriter, req *http.Request) {
		body := mustRead(req.Body)
		if req.Method != http.MethodPut || !strings.Contains(body, `"role":"member"`) {
			t.Errorf("unexpected membership call: %s %s", req.Method, body)
		}
		calls = append(calls, req.Method+":hubot")
		mustWrite(w, `{"state":"active","role":"member"}`)
	})
	mux.HandleFunc("/graphql", func(w http.ResponseWriter, req *http.Request) {
		t.Errorf("unexpected GraphQL call: %s", mustRead(req.Body))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, req *http.Request) {
		t.Errorf("unexpected call: %s %s", req.Method, req.URL.Path)
	})

	meta, _ := newEnterpriseAppMeta(mux)
	v3, _, err := organizationClients(context.Background(), meta, "some-awesome-org")
	if err != nil {
		t.Fatalf("clients: %s", err)
	}

	if err := removeUsers(context.Background(), v3, []any{"hubot"}, "some-awesome-org"); err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	if got, want := strings.Join(calls, ","), "PUT:hubot"; got != want {
		t.Errorf("calls = %s, want %s", got, want)
	}
}

// GitHub logins are case-insensitive. A name that differs in case only must not plan a replacement.
func TestResourceGithubEnterpriseOrganizationNameCaseIsNotAChange(t *testing.T) {
	t.Parallel()

	r := resourceGithubEnterpriseOrganization()
	state := &terraform.InstanceState{ID: "O_kgDOCg7Zxw", Attributes: map[string]string{
		"id":             "O_kgDOCg7Zxw",
		"enterprise_id":  "E_kgDNAbc",
		"name":           "Some-Awesome-Org",
		"billing_email":  "octocat@octo.cat",
		"admin_logins.#": "0",
	}}

	for name, wantReplace := range map[string]bool{
		"some-awesome-org": false,
		"SOME-AWESOME-ORG": false,
		"other-org":        true,
	} {
		config := terraform.NewResourceConfigRaw(map[string]any{
			"enterprise_id": "E_kgDNAbc",
			"name":          name,
			"billing_email": "octocat@octo.cat",
		})
		diff, err := r.SimpleDiff(context.Background(), state, config, nil)
		if err != nil {
			t.Fatalf("diff for %q: %s", name, err)
		}
		gotReplace := diff != nil && diff.Attributes["name"] != nil && diff.Attributes["name"].RequiresNew
		if gotReplace != wantReplace {
			t.Errorf("name %q: replace = %t, want %t (diff %v)", name, gotReplace, wantReplace, diff)
		}
	}
}

// The import finds an organization when the login in the import ID differs in case only.
func TestGetEnterpriseOrganizationIdIgnoresCase(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/graphql", func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mustWrite(w, `{"data":{"enterprise":{"organizations":{"nodes":[{"id":"O_other","login":"Foo-Bar"},{"id":"O_foo","login":"Foo"}],"pageInfo":{"hasNextPage":false,"endCursor":""}}}}}`)
	})

	got, err := getEnterpriseOrganizationId(context.Background(), newTestGraphQLClient(mux), "octo-enterprise", "foo")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	if got != "O_foo" {
		t.Errorf("id = %q, want O_foo", got)
	}
}

// The billing email is used only when the organization is created. A change for an existing organization is
// not a change: a GitHub App cannot change it, and the billing contacts are managed at the enterprise level.
func TestResourceGithubEnterpriseOrganizationBillingEmailOnlyAtCreate(t *testing.T) {
	t.Parallel()

	r := resourceGithubEnterpriseOrganization()
	config := terraform.NewResourceConfigRaw(map[string]any{
		"enterprise_id": "E_kgDNAbc",
		"name":          "some-awesome-org",
		"billing_email": "new@octo.cat",
	})

	created, err := r.SimpleDiff(context.Background(), nil, config, nil)
	if err != nil {
		t.Fatalf("diff for a new organization: %s", err)
	}
	if created == nil || created.Attributes["billing_email"] == nil || created.Attributes["billing_email"].New != "new@octo.cat" {
		t.Fatalf("expected billing_email in the plan of a new organization, got %v", created)
	}

	state := &terraform.InstanceState{ID: "O_kgDOCg7Zxw", Attributes: map[string]string{
		"id":             "O_kgDOCg7Zxw",
		"enterprise_id":  "E_kgDNAbc",
		"name":           "some-awesome-org",
		"billing_email":  "old@octo.cat",
		"admin_logins.#": "0",
	}}
	existing, err := r.SimpleDiff(context.Background(), state, config, nil)
	if err != nil {
		t.Fatalf("diff for an existing organization: %s", err)
	}
	if existing != nil && existing.Attributes["billing_email"] != nil {
		t.Errorf("expected no billing_email change for an existing organization, got %v", existing.Attributes["billing_email"])
	}
}

// Update never sends the billing email, also when other fields change.
func TestResourceGithubEnterpriseOrganizationUpdateDoesNotSetBillingEmail(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/orgs/some-awesome-org/installation", func(w http.ResponseWriter, req *http.Request) {
		mustWrite(w, `{"id":42}`)
	})
	mux.HandleFunc("/orgs/some-awesome-org", func(w http.ResponseWriter, req *http.Request) {
		body := mustRead(req.Body)
		if strings.Contains(body, "billing_email") {
			t.Errorf("unexpected billing_email in %s %s: %s", req.Method, req.URL.Path, body)
		}
		mustWrite(w, `{"login":"some-awesome-org"}`)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, req *http.Request) {
		t.Errorf("unexpected call: %s %s", req.Method, req.URL.Path)
	})
	meta, _ := newEnterpriseAppMeta(mux)

	r := resourceGithubEnterpriseOrganization()
	state := &terraform.InstanceState{ID: "O_kgDOCg7Zxw", Attributes: map[string]string{
		"id":             "O_kgDOCg7Zxw",
		"enterprise_id":  "E_kgDNAbc",
		"name":           "some-awesome-org",
		"billing_email":  "old@octo.cat",
		"admin_logins.#": "0",
	}}
	config := terraform.NewResourceConfigRaw(map[string]any{
		"enterprise_id": "E_kgDNAbc",
		"name":          "some-awesome-org",
		"description":   "Created with terraform",
		"billing_email": "new@octo.cat",
	})
	diff, err := r.SimpleDiff(context.Background(), state, config, nil)
	if err != nil {
		t.Fatalf("diff: %s", err)
	}
	newState, diags := r.Apply(context.Background(), state, diff, meta)
	if diags.HasError() {
		t.Fatalf("unexpected error: %v", diags)
	}
	if got := newState.Attributes["billing_email"]; got != "old@octo.cat" {
		t.Errorf("billing_email = %q, want old@octo.cat", got)
	}
}

// newAdditionalAppsHandler serves the enterprise API for some-awesome-org. listed is the JSON list of
// installations; installs records the bodies of the install requests.
func newAdditionalAppsHandler(t *testing.T, listed string, installStatus int) (*http.ServeMux, *[]string) {
	t.Helper()

	var installs []string
	mux := http.NewServeMux()
	mux.HandleFunc("/graphql", func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mustWrite(w, `{"data":{"node":{"slug":"octo-enterprise"}}}`)
	})
	mux.HandleFunc("/orgs/some-awesome-org/installation", func(w http.ResponseWriter, req *http.Request) {
		mustWrite(w, `{"id":42}`)
	})
	mux.HandleFunc("/enterprises/octo-enterprise/apps/organizations/some-awesome-org/installations", func(w http.ResponseWriter, req *http.Request) {
		switch req.Method {
		case http.MethodGet:
			mustWrite(w, listed)
		case http.MethodPost:
			installs = append(installs, mustRead(req.Body))
			w.WriteHeader(installStatus)
			mustWrite(w, `{"id":7}`)
		default:
			t.Errorf("unexpected method %s", req.Method)
		}
	})
	mux.HandleFunc("/apps/new-app", func(w http.ResponseWriter, req *http.Request) {
		mustWrite(w, `{"slug":"new-app","client_id":"Iv23new"}`)
	})
	mux.HandleFunc("/apps/already-there", func(w http.ResponseWriter, req *http.Request) {
		t.Errorf("unexpected lookup of an installed app")
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, req *http.Request) {
		t.Errorf("unexpected call: %s %s", req.Method, req.URL.Path)
	})
	return mux, &installs
}

// newAdditionalAppsDiff returns the state of an organization with the app, and a plan that sets
// additional_app_slugs.
func newAdditionalAppsDiff(t *testing.T, slugs []any) (*terraform.InstanceState, *terraform.InstanceDiff) {
	t.Helper()
	r := resourceGithubEnterpriseOrganization()
	state := &terraform.InstanceState{ID: "O_kgDOCg7Zxw", Attributes: map[string]string{
		"id":                     "O_kgDOCg7Zxw",
		"enterprise_id":          "E_kgDNAbc",
		"name":                   "some-awesome-org",
		"billing_email":          "octocat@octo.cat",
		"admin_logins.#":         "0",
		"additional_app_slugs.#": "0",
		"app_setup_pending":      "false",
	}}
	config := terraform.NewResourceConfigRaw(map[string]any{
		"enterprise_id":        "E_kgDNAbc",
		"name":                 "some-awesome-org",
		"billing_email":        "octocat@octo.cat",
		"additional_app_slugs": slugs,
	})
	diff, err := r.SimpleDiff(context.Background(), state, config, nil)
	if err != nil {
		t.Fatalf("diff: %s", err)
	}
	return state, diff
}

// A change of additional_app_slugs installs the missing apps without repository access, and skips the
// installed ones.
func TestResourceGithubEnterpriseOrganizationUpdateInstallsAdditionalApps(t *testing.T) {
	t.Parallel()

	mux, installs := newAdditionalAppsHandler(t, `[{"id":1,"app_slug":"provider-app"},{"id":2,"app_slug":"Already-There"}]`, http.StatusCreated)
	meta, _ := newEnterpriseAppMeta(mux)

	state, diff := newAdditionalAppsDiff(t, []any{"already-there", "new-app"})
	newState, diags := resourceGithubEnterpriseOrganization().Apply(context.Background(), state, diff, meta)
	if diags.HasError() {
		t.Fatalf("unexpected error: %v", diags)
	}
	if len(*installs) != 1 {
		t.Fatalf("install requests = %d, want 1: %v", len(*installs), *installs)
	}
	body := (*installs)[0]
	if !strings.Contains(body, `"client_id":"Iv23new"`) || !strings.Contains(body, `"repository_selection":"none"`) {
		t.Errorf("unexpected install request: %s", body)
	}
	if got := newState.Attributes["additional_app_slugs.#"]; got != "2" {
		t.Errorf("additional_app_slugs.# = %q, want 2", got)
	}
}

// An installation that exists is not changed, also when it is suspended: the install request would
// unsuspend it.
func TestResourceGithubEnterpriseOrganizationAdditionalAppsKeepSuspendedInstallation(t *testing.T) {
	t.Parallel()

	mux, installs := newAdditionalAppsHandler(t, `[{"id":3,"app_slug":"new-app","suspended_at":"2026-11-01T00:00:00Z"}]`, http.StatusCreated)
	meta, _ := newEnterpriseAppMeta(mux)

	state, diff := newAdditionalAppsDiff(t, []any{"new-app"})
	if _, diags := resourceGithubEnterpriseOrganization().Apply(context.Background(), state, diff, meta); diags.HasError() {
		t.Fatalf("unexpected error: %v", diags)
	}
	if len(*installs) != 0 {
		t.Errorf("install requests = %v, want none", *installs)
	}
}

// When the install fails, additional_app_slugs_pending records the app, so the next apply tries again. The state
// cannot keep the previous additional_app_slugs: through the gRPC server, the SDK stores the planned set (see
// TestResourceGithubEnterpriseOrganizationAdditionalAppsRetryAfterFailure).
func TestResourceGithubEnterpriseOrganizationAdditionalAppsFailureRecordsPendingApps(t *testing.T) {
	t.Parallel()

	mux, _ := newAdditionalAppsHandler(t, `[]`, http.StatusUnprocessableEntity)
	meta, _ := newEnterpriseAppMeta(mux)

	state, diff := newAdditionalAppsDiff(t, []any{"new-app"})
	newState, diags := resourceGithubEnterpriseOrganization().Apply(context.Background(), state, diff, meta)
	if !diags.HasError() || !strings.Contains(diags[0].Summary, `could not install GitHub App "new-app"`) {
		t.Fatalf("expected an install error, got %v", diags)
	}
	if got := newState.Attributes["additional_app_slugs_pending.#"]; got != "1" || newState.Attributes["additional_app_slugs_pending.0"] != "new-app" {
		t.Errorf("additional_app_slugs_pending = %v, want [new-app]", newState.Attributes)
	}
}

// Without a change of additional_app_slugs, Update does not call the enterprise installation API.
func TestResourceGithubEnterpriseOrganizationUpdateWithoutAdditionalAppsChange(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/orgs/some-awesome-org/installation", func(w http.ResponseWriter, req *http.Request) {
		mustWrite(w, `{"id":42}`)
	})
	mux.HandleFunc("/orgs/some-awesome-org/memberships/octocat", func(w http.ResponseWriter, req *http.Request) {
		mustWrite(w, `{"state":"active","role":"admin"}`)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, req *http.Request) {
		t.Errorf("unexpected call: %s %s", req.Method, req.URL.Path)
	})
	meta, _ := newEnterpriseAppMeta(mux)

	if diags := resourceGithubEnterpriseOrganizationUpdate(context.Background(), newAdminUpdateData(t), meta); diags.HasError() {
		t.Fatalf("unexpected error: %v", diags)
	}
}

// The setup of a new organization installs the additional apps too.
func TestFinishAppSetupInstallsAdditionalApps(t *testing.T) {
	t.Parallel()

	mux, installs := newAdditionalAppsHandler(t, `[{"id":1,"app_slug":"provider-app"}]`, http.StatusCreated)
	meta, _ := newEnterpriseAppMeta(mux)

	data := schema.TestResourceDataRaw(t, resourceGithubEnterpriseOrganization().Schema, map[string]any{
		"enterprise_id":        "E_kgDNAbc",
		"name":                 "some-awesome-org",
		"billing_email":        "octocat@octo.cat",
		"additional_app_slugs": []any{"new-app"},
	})
	data.SetId("O_kgDOCg7Zxw")

	if err := finishAppSetup(context.Background(), data, meta); err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	if len(*installs) != 1 || !strings.Contains((*installs)[0], `"client_id":"Iv23new"`) {
		t.Errorf("install requests = %v, want one for new-app", *installs)
	}
	if pending, ok := data.Get("app_setup_pending").(bool); !ok || pending {
		t.Errorf("app_setup_pending = %v, want false", data.Get("app_setup_pending"))
	}
}

// With a token, additional_app_slugs is not used, and Update warns.
func TestResourceGithubEnterpriseOrganizationAdditionalAppsWithTokenWarns(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, req *http.Request) {
		t.Errorf("unexpected call: %s %s", req.Method, req.URL.Path)
	})
	v3, _ := github.NewClient(github.WithHTTPClient(&http.Client{Transport: localRoundTripper{handler: mux}}))
	meta := &Owner{v3client: v3, v4client: newTestGraphQLClient(mux), maxPerPage: 100}

	state, diff := newAdditionalAppsDiff(t, []any{"new-app"})
	data, err := schema.InternalMap(resourceGithubEnterpriseOrganization().Schema).Data(state, diff)
	if err != nil {
		t.Fatalf("data: %s", err)
	}
	diags := resourceGithubEnterpriseOrganizationUpdate(context.Background(), data, meta)
	if diags.HasError() || len(diags) != 1 || !strings.Contains(diags[0].Summary, "additional_app_slugs is not used") {
		t.Fatalf("expected one warning, got %v", diags)
	}
}
