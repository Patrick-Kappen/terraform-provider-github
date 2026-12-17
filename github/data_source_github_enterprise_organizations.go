package github

import (
	"context"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/shurcooL/githubv4"
)

// dataSourceGithubEnterpriseOrganizations lists the organizations of an enterprise. It works with a personal
// access token of an enterprise owner, and with the installation of a GitHub App on the enterprise.
func dataSourceGithubEnterpriseOrganizations() *schema.Resource {
	return &schema.Resource{
		Description: "Lists the organizations of an enterprise.",
		ReadContext: dataSourceGithubEnterpriseOrganizationsRead,
		Schema: map[string]*schema.Schema{
			"enterprise_slug": {
				Type:        schema.TypeString,
				Required:    true,
				Description: "The slug of the enterprise.",
			},
			"logins": {
				Type:        schema.TypeList,
				Computed:    true,
				Elem:        &schema.Schema{Type: schema.TypeString},
				Description: "The logins of the organizations, sorted without regard to case.",
			},
			"organizations": {
				Type:        schema.TypeList,
				Computed:    true,
				Description: "The organizations of the enterprise, sorted by login without regard to case.",
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"id": {
							Type:        schema.TypeString,
							Computed:    true,
							Description: "The node ID of the organization.",
						},
						"database_id": {
							Type:        schema.TypeInt,
							Computed:    true,
							Description: "The database ID of the organization.",
						},
						"login": {
							Type:        schema.TypeString,
							Computed:    true,
							Description: "The login of the organization.",
						},
						"name": {
							Type:        schema.TypeString,
							Computed:    true,
							Description: "The display name of the organization.",
						},
					},
				},
			},
		},
	}
}

type enterpriseOrganization struct {
	ID         string
	DatabaseID int
	Login      string
	Name       string
}

// listEnterpriseOrganizations returns all organizations of the enterprise, through all pages.
func listEnterpriseOrganizations(ctx context.Context, v4 *githubv4.Client, enterpriseSlug string) ([]enterpriseOrganization, error) {
	var query struct {
		Enterprise struct {
			Organizations struct {
				Nodes []struct {
					Id         githubv4.String
					DatabaseId githubv4.Int
					Login      githubv4.String
					Name       githubv4.String
				}
				PageInfo struct {
					HasNextPage githubv4.Boolean
					EndCursor   githubv4.String
				}
			} `graphql:"organizations(first: 100, after: $cursor)"`
		} `graphql:"enterprise(slug: $slug)"`
	}

	variables := map[string]any{
		"slug":   githubv4.String(enterpriseSlug),
		"cursor": (*githubv4.String)(nil),
	}

	var orgs []enterpriseOrganization
	for {
		if err := v4.Query(ctx, &query, variables); err != nil {
			return nil, err
		}

		for _, node := range query.Enterprise.Organizations.Nodes {
			orgs = append(orgs, enterpriseOrganization{
				ID:         string(node.Id),
				DatabaseID: int(node.DatabaseId),
				Login:      string(node.Login),
				Name:       string(node.Name),
			})
		}

		if !query.Enterprise.Organizations.PageInfo.HasNextPage {
			break
		}
		variables["cursor"] = new(query.Enterprise.Organizations.PageInfo.EndCursor)
	}

	sort.SliceStable(orgs, func(i, j int) bool {
		return strings.ToLower(orgs[i].Login) < strings.ToLower(orgs[j].Login)
	})
	return orgs, nil
}

func dataSourceGithubEnterpriseOrganizationsRead(ctx context.Context, d *schema.ResourceData, m any) diag.Diagnostics {
	meta, _ := m.(*Owner)
	slug, _ := d.Get("enterprise_slug").(string)

	orgs, err := listEnterpriseOrganizations(ctx, meta.v4client, slug)
	if err != nil {
		return diag.Errorf("could not list the organizations of enterprise %q: %s", slug, err)
	}

	logins := make([]any, 0, len(orgs))
	organizations := make([]any, 0, len(orgs))
	for _, org := range orgs {
		logins = append(logins, org.Login)
		organizations = append(organizations, map[string]any{
			"id":          org.ID,
			"database_id": org.DatabaseID,
			"login":       org.Login,
			"name":        org.Name,
		})
	}

	d.SetId(slug)
	if err := d.Set("logins", logins); err != nil {
		return diag.FromErr(err)
	}
	return diag.FromErr(d.Set("organizations", organizations))
}
