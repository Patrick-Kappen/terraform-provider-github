package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/google/go-github/v92/github"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/shurcooL/githubv4"
)

func isSAMLEnforcementError(err error) bool {
	if err == nil {
		return false
	}

	if ghErr, ok := errors.AsType[*github.ErrorResponse](err); ok {
		return ghErr.Response.StatusCode == 403 && strings.Contains(ghErr.Message, "SAML enforcement")
	}

	return strings.Contains(err.Error(), "Resource protected by organization SAML enforcement")
}

// organizationClients returns clients that can act on the organization. With a GitHub App these are
// the clients of the app installation on that organization; otherwise the provider clients.
func organizationClients(ctx context.Context, meta *Owner, orgName string) (*github.Client, *githubv4.Client, error) {
	if meta.appSource == nil {
		return meta.v3client, meta.v4client, nil
	}

	v3, err := meta.appSource.OwnerRESTClient(ctx, orgName)
	if err != nil {
		return nil, nil, err
	}

	v4, err := meta.appSource.OwnerGraphQLClient(ctx, orgName)
	if err != nil {
		return nil, nil, err
	}

	return v3, v4, nil
}

// installationPoll defines how long to wait for a new app installation to become visible.
type installationPoll struct {
	interval time.Duration
	attempts int
}

var defaultInstallationPoll = installationPoll{interval: 2 * time.Second, attempts: 15}

// ownerForgetter is implemented by app sources that cache clients per owner.
type ownerForgetter interface {
	ForgetOwner(owner string)
}

// forgetOrganizationClients drops cached clients for the organization, so a stale installation is not
// reused after the app was installed on, or the organization was deleted from, the enterprise.
func forgetOrganizationClients(meta *Owner, orgName string) {
	if f, ok := meta.appSource.(ownerForgetter); ok {
		f.ForgetOwner(orgName)
	}
}

// appInstallationSuspendedError reports that the GitHub App is installed on the organization but suspended.
// The resource never unsuspends an installation itself.
type appInstallationSuspendedError struct {
	orgName string
}

func (e *appInstallationSuspendedError) Error() string {
	return fmt.Sprintf("the GitHub App installation on organization %q is suspended; unsuspend it before managing the organization with this resource", e.orgName)
}

// organizationInstallationID returns the ID of the installation of the authenticated GitHub App on the
// organization, or 0 when the app is not installed there. A suspended installation is an
// appInstallationSuspendedError.
func organizationInstallationID(ctx context.Context, meta *Owner, orgName string) (int64, error) {
	appClient, err := meta.appSource.RESTClient()
	if err != nil {
		return 0, err
	}

	installation, resp, err := appClient.Apps.GetOrganizationInstallation(ctx, orgName)
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusNotFound {
			return 0, nil
		}
		return 0, fmt.Errorf("could not look up the GitHub App installation on organization %q: %w", orgName, err)
	}
	if installation.SuspendedAt != nil {
		return 0, &appInstallationSuspendedError{orgName: orgName}
	}

	return installation.GetID(), nil
}

func errAppNotInstalled(orgName string) error {
	return fmt.Errorf("the GitHub App is not installed on organization %q; install it on the organization before importing or managing it with this resource", orgName)
}

// requireAppOnOrganization returns an error when the authenticated GitHub App is not installed on the
// organization. It never installs the app.
func requireAppOnOrganization(ctx context.Context, meta *Owner, orgName string) error {
	installationID, err := organizationInstallationID(ctx, meta, orgName)
	if err != nil {
		return err
	}
	if installationID == 0 {
		return errAppNotInstalled(orgName)
	}
	return nil
}

// ensureAppOnOrganization installs the authenticated GitHub App on an enterprise-owned organization when it
// is not installed yet, waits until the installation can be resolved, and returns its ID.
func ensureAppOnOrganization(ctx context.Context, meta *Owner, enterpriseId, orgName string, poll installationPoll) (int64, error) {
	installationID, err := organizationInstallationID(ctx, meta, orgName)
	if err != nil || installationID != 0 {
		return installationID, err
	}

	err = installAppOnOrganization(ctx, meta, enterpriseId, orgName)
	if err != nil {
		return 0, err
	}
	forgetOrganizationClients(meta, orgName)

	for attempt := 1; attempt <= poll.attempts; attempt++ {
		installationID, err = organizationInstallationID(ctx, meta, orgName)
		if err != nil || installationID != 0 {
			return installationID, err
		}
		tflog.Debug(ctx, "Waiting for the GitHub App installation on the organization", map[string]any{"org_name": orgName, "attempt": attempt})
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(poll.interval):
		}
	}

	return 0, fmt.Errorf("GitHub App was installed on organization %q but the installation could not be resolved yet", orgName)
}

// finishAppSetup installs the GitHub App on an organization this resource created and applies the
// organization-level settings that need that installation. It records the result in state.
func finishAppSetup(ctx context.Context, data *schema.ResourceData, meta *Owner) error {
	orgName := data.Get("name").(string)

	installationID, err := ensureAppOnOrganization(ctx, meta, data.Get("enterprise_id").(string), orgName, defaultInstallationPoll)
	if err != nil {
		return err
	}
	if err := data.Set("app_installation_id", installationID); err != nil {
		return err
	}

	v3, _, err := organizationClients(ctx, meta, orgName)
	if err != nil {
		return err
	}

	if description := data.Get("description").(string); description != "" {
		_, _, err = v3.Organizations.Edit(ctx, orgName, &github.Organization{Description: new(description)})
		if err != nil {
			return err
		}
	}

	if _, err := installAdditionalApps(ctx, data, meta, orgName); err != nil {
		return err
	}
	if err := data.Set("additional_app_slugs_pending", []string{}); err != nil {
		return err
	}

	return data.Set("app_setup_pending", false)
}

// installAdditionalApps installs the GitHub Apps of additional_app_slugs on the organization through the
// enterprise, without repository access, when they are not installed yet. An existing installation, also a
// suspended one, is not changed: the install request would unsuspend it. It returns the apps that are not
// installed after an error.
//
// The install request needs the client ID of the app. additional_app_client_ids gives it. Without it, the
// provider reads the app by its slug, which works only for an app that the token can see: GitHub returns 404
// for an enterprise-owned private app to an installation token.
func installAdditionalApps(ctx context.Context, data *schema.ResourceData, meta *Owner, orgName string) ([]string, error) {
	slugs := additionalAppSlugs(data)
	if len(slugs) == 0 {
		return nil, nil
	}

	enterpriseID, _ := data.Get("enterprise_id").(string)
	enterpriseSlug, err := getEnterpriseSlug(ctx, meta.v4client, enterpriseID)
	if err != nil {
		return slugs, err
	}

	installed := map[string]bool{}
	opts := &github.ListOptions{PerPage: 100}
	for {
		installations, resp, err := meta.v3client.Enterprise.ListAppInstallations(ctx, enterpriseSlug, orgName, opts)
		if err != nil {
			return slugs, fmt.Errorf("could not list the GitHub App installations on organization %q: %w", orgName, err)
		}
		for _, installation := range installations {
			installed[strings.ToLower(installation.GetAppSlug())] = true
		}
		if resp == nil || resp.NextPage == 0 {
			break
		}
		opts.Page = resp.NextPage
	}

	var missing []string
	for _, slug := range slugs {
		if !installed[strings.ToLower(slug)] {
			missing = append(missing, slug)
		}
	}

	clientIDs := additionalAppClientIDs(data)
	for i, slug := range missing {
		clientID := clientIDs[strings.ToLower(slug)]
		if clientID == "" {
			app, _, err := meta.v3client.Apps.Get(ctx, slug)
			if err != nil {
				if isGitHubNotFound(err) {
					return missing[i:], fmt.Errorf("could not read GitHub App %q: not found for the token of the provider. "+
						"An enterprise-owned private app needs its client ID in additional_app_client_ids: %w", slug, err)
				}
				return missing[i:], fmt.Errorf("could not read GitHub App %q: %w", slug, err)
			}
			clientID = app.GetClientID()
		}
		_, _, err = meta.v3client.Enterprise.InstallApp(ctx, enterpriseSlug, orgName, github.InstallAppRequest{
			ClientID:            clientID,
			RepositorySelection: "none",
		})
		if err != nil {
			return missing[i:], fmt.Errorf("could not install GitHub App %q on organization %q: %w", slug, orgName, err)
		}
		tflog.Info(ctx, "Installed an additional GitHub App on the organization", map[string]any{"org_name": orgName, "app_slug": slug})
	}

	return nil, nil
}

// additionalAppClientIDs returns additional_app_client_ids by lower-case slug.
func additionalAppClientIDs(data *schema.ResourceData) map[string]string {
	raw, _ := data.Get("additional_app_client_ids").(map[string]any)
	out := make(map[string]string, len(raw))
	for slug, v := range raw {
		if id, ok := v.(string); ok && id != "" {
			out[strings.ToLower(slug)] = id
		}
	}
	return out
}

// additionalAppsPendingValue returns the current value of additional_app_slugs_pending, never nil.
func additionalAppsPendingValue(data *schema.ResourceData) []string {
	list, _ := data.Get("additional_app_slugs_pending").([]any)
	out := make([]string, 0, len(list))
	for _, v := range list {
		if slug, ok := v.(string); ok {
			out = append(out, slug)
		}
	}
	return out
}

// additionalAppsPending returns additional_app_slugs_pending of the prior state.
func additionalAppsPending(data interface{ GetChange(string) (any, any) }) []string {
	old, _ := data.GetChange("additional_app_slugs_pending")
	list, _ := old.([]any)
	out := make([]string, 0, len(list))
	for _, v := range list {
		if slug, ok := v.(string); ok {
			out = append(out, slug)
		}
	}
	return out
}

// additionalAppSlugs returns the sorted slugs of additional_app_slugs.
func additionalAppSlugs(data *schema.ResourceData) []string {
	set, ok := data.Get("additional_app_slugs").(*schema.Set)
	if !ok {
		return nil
	}
	slugs := make([]string, 0, set.Len())
	for _, v := range set.List() {
		if slug, ok := v.(string); ok && slug != "" {
			slugs = append(slugs, slug)
		}
	}
	sort.Strings(slugs)
	return slugs
}

// additionalAppsWithTokenWarning warns that additional_app_slugs has no effect without GitHub App authentication.
func additionalAppsWithTokenWarning(data *schema.ResourceData) diag.Diagnostics {
	if len(additionalAppSlugs(data)) == 0 {
		return nil
	}
	return diag.Diagnostics{{
		Severity: diag.Warning,
		Summary:  "additional_app_slugs is not used",
		Detail:   "The provider does not authenticate as a GitHub App. additional_app_slugs is used only with GitHub App authentication.",
	}}
}

// customizeDiffEnterpriseOrganization plans the completion of an unfinished GitHub App setup, so that the
// next apply runs Update even when the configuration did not change.
//
// It also plans an install of the additional apps when additional_app_slugs changes, or when the last apply
// could not install an app (additional_app_slugs_pending). additional_app_slugs is a set: after a failed apply,
// the SDK stores the planned set, so the set alone cannot show that an install is still missing.
func customizeDiffEnterpriseOrganization(_ context.Context, diff *schema.ResourceDiff, _ any) error {
	if diff.Id() == "" {
		return nil
	}
	if diff.HasChange("additional_app_slugs") || len(additionalAppsPending(diff)) > 0 {
		if err := diff.SetNewComputed("additional_app_slugs_pending"); err != nil {
			return err
		}
	}
	if pending, _ := diff.Get("app_setup_pending").(bool); !pending {
		return nil
	}
	if err := diff.SetNew("app_setup_pending", false); err != nil {
		return err
	}
	return diff.SetNewComputed("app_installation_id")
}

// installAppOnOrganization installs the authenticated GitHub App on an enterprise-owned organization
// so that the app can manage the organization it just created.
func installAppOnOrganization(ctx context.Context, meta *Owner, enterpriseId, orgName string) error {
	appClient, err := meta.appSource.RESTClient()
	if err != nil {
		return err
	}

	app, _, err := appClient.Apps.Get(ctx, "")
	if err != nil {
		return fmt.Errorf("could not read the authenticated GitHub App: %w", err)
	}

	enterpriseSlug, err := getEnterpriseSlug(ctx, meta.v4client, enterpriseId)
	if err != nil {
		return err
	}

	_, _, err = meta.v3client.Enterprise.InstallApp(ctx, enterpriseSlug, orgName, github.InstallAppRequest{
		ClientID:            app.GetClientID(),
		RepositorySelection: "all",
	})
	if err != nil {
		return fmt.Errorf("could not install GitHub App %q on organization %q: %w", app.GetSlug(), orgName, err)
	}

	return nil
}

func getEnterpriseSlug(ctx context.Context, v4 *githubv4.Client, enterpriseId string) (string, error) {
	var query struct {
		Node struct {
			Enterprise struct {
				Slug githubv4.String
			} `graphql:"... on Enterprise"`
		} `graphql:"node(id: $id)"`
	}

	err := v4.Query(ctx, &query, map[string]any{"id": githubv4.ID(enterpriseId)})
	if err != nil {
		return "", err
	}

	if query.Node.Enterprise.Slug == "" {
		return "", fmt.Errorf("could not resolve enterprise_id %q to an enterprise", enterpriseId)
	}

	return string(query.Node.Enterprise.Slug), nil
}

func resourceGithubEnterpriseOrganization() *schema.Resource {
	return &schema.Resource{
		CreateContext: resourceGithubEnterpriseOrganizationCreate,
		ReadContext:   resourceGithubEnterpriseOrganizationRead,
		UpdateContext: resourceGithubEnterpriseOrganizationUpdate,
		DeleteContext: resourceGithubEnterpriseOrganizationDelete,
		CustomizeDiff: customizeDiffEnterpriseOrganization,
		Importer: &schema.ResourceImporter{
			StateContext: resourceGithubEnterpriseOrganizationImport,
		},
		Schema: map[string]*schema.Schema{
			"enterprise_id": {
				Type:        schema.TypeString,
				Required:    true,
				ForceNew:    true,
				Description: "The ID of the enterprise.",
			},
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
			"name": {
				Type:     schema.TypeString,
				Required: true,
				ForceNew: true,
				// GitHub logins are case-insensitive. A difference in case only must not replace the organization.
				DiffSuppressFunc: caseInsensitive(),
				Description:      "The name of the organization. A difference in case only is not a change.",
			},
			"display_name": {
				Type:        schema.TypeString,
				Optional:    true,
				Description: "The display name of the organization.",
			},
			"description": {
				Type:        schema.TypeString,
				Optional:    true,
				Description: "The description of the organization.",
			},
			"admin_logins": {
				Type:        schema.TypeSet,
				Required:    true,
				Description: "List of organization owner usernames.",
				Elem: &schema.Schema{
					Type: schema.TypeString,
				},
			},
			"billing_email": {
				Type:     schema.TypeString,
				Required: true,
				// GitHub uses the billing email when it creates the organization. After that, the billing
				// contacts of an enterprise organization are managed at the enterprise level, and a GitHub App
				// cannot change the billing email (422). A change for an existing organization is not a change.
				DiffSuppressFunc: billingEmailOnlyAtCreate,
				Description:      "The billing email address. Used only when the organization is created; a later change is ignored.",
			},
			"additional_app_slugs": {
				Type:     schema.TypeSet,
				Optional: true,
				Elem:     &schema.Schema{Type: schema.TypeString},
				Description: "Slugs of other GitHub Apps to install on the organization, without repository access. " +
					"Only used when the provider authenticates as a GitHub App. A missing app is installed when the organization is created, when this list changes, and after a failed install (additional_app_slugs_pending). " +
					"An existing installation, also a suspended one, is not changed, and an app that is removed from the list is not uninstalled.",
			},
			"additional_app_client_ids": {
				Type:     schema.TypeMap,
				Optional: true,
				Elem:     &schema.Schema{Type: schema.TypeString},
				Description: "The client IDs of the apps of additional_app_slugs, by slug. The provider uses the client ID to install an app. " +
					"Without it, the provider reads the app by its slug, which works only for an app that its token can see. " +
					"An enterprise-owned private app needs its client ID.",
			},
			"additional_app_slugs_pending": {
				Type:     schema.TypeList,
				Computed: true,
				Elem:     &schema.Schema{Type: schema.TypeString},
				Description: "The apps of additional_app_slugs that the last apply could not install. " +
					"When it is not empty, the next plan shows a change, and the next apply tries again.",
			},
			"app_installation_id": {
				Type:        schema.TypeInt,
				Computed:    true,
				Description: "The ID of the installation of the provider's GitHub App on the organization. Only set when the provider authenticates as a GitHub App.",
			},
			"app_setup_pending": {
				Type:        schema.TypeBool,
				Computed:    true,
				Description: "Whether the GitHub App could not yet be installed on the organization after it was created. The next apply finishes the setup.",
			},
		},
	}
}

func resourceGithubEnterpriseOrganizationCreate(ctx context.Context, data *schema.ResourceData, m any) diag.Diagnostics {
	meta, _ := m.(*Owner)
	var mutate struct {
		CreateEnterpriseOrganization struct {
			Organization struct {
				ID         githubv4.ID
				DatabaseId githubv4.Int
			}
		} `graphql:"createEnterpriseOrganization(input:$input)"`
	}

	v3 := meta.v3client
	v4 := meta.v4client

	var adminLogins []githubv4.String
	for _, v := range data.Get("admin_logins").(*schema.Set).List() {
		adminLogins = append(adminLogins, githubv4.String(v.(string)))
	}

	profileName := data.Get("display_name").(string)
	if profileName == "" {
		profileName = data.Get("name").(string)
	}

	input := githubv4.CreateEnterpriseOrganizationInput{
		EnterpriseID: data.Get("enterprise_id"),
		Login:        githubv4.String(data.Get("name").(string)),
		ProfileName:  githubv4.String(profileName),
		BillingEmail: githubv4.String(data.Get("billing_email").(string)),
		AdminLogins:  adminLogins,
	}

	err := v4.Mutate(ctx, &mutate, input, nil)
	if err != nil {
		return diag.FromErr(err)
	}
	data.SetId(fmt.Sprintf("%s", mutate.CreateEnterpriseOrganization.Organization.ID))

	// The provider does not read after write, so database_id has to be populated here or it stays
	// unset until the next refresh, which breaks same-apply references such as
	// github_enterprise_actions_runner_group.selected_organization_ids.
	if err := data.Set("database_id", mutate.CreateEnterpriseOrganization.Organization.DatabaseId); err != nil {
		return diag.FromErr(err)
	}

	// We use the V3 api to set the description of the org, because there is no mutator in the V4 API to edit the org's
	// description

	//NOTE: There is some odd behavior here when using an EMU with SSO. If the user token has been granted permission to
	//ANY ORG in the enterprise, then this works, provided that our token has sufficient permission. If the user token
	//has not been added to any orgs, then this will fail.
	//
	//Unfortunately, there is no way in the api to grant a token permission to access an org. This needs to be done
	//via the UI. This means our resource will work fine if the user has sufficient admin permissions and at least one
	//org exists. It also means that we can't use terraform to automate creation of the very first org in an enterprise.
	//That sucks a little, but seems like a restriction we can live with.
	//
	//It would be nice if there was an API available in github to enable a token for SSO.

	orgName := data.Get("name").(string)

	if meta.appSource != nil {
		err = finishAppSetup(ctx, data, meta)
		if err != nil {
			// The organization exists, so returning an error would taint it and the next apply would delete
			// and recreate it. Keep it in state, mark the setup as pending and warn; the next apply finishes it.
			_ = data.Set("app_setup_pending", true)
			return diag.Diagnostics{{
				Severity: diag.Warning,
				Summary:  fmt.Sprintf("Organization %q was created, but the GitHub App could not be set up on it", orgName),
				Detail:   fmt.Sprintf("%s\n\nThe organization is kept in state. Run terraform apply again to install the app and apply the remaining settings.", err),
			}}
		}
		return nil
	}

	warnings := additionalAppsWithTokenWarning(data)

	description := data.Get("description").(string)
	if description != "" {
		_, _, err = v3.Organizations.Edit(
			ctx,
			orgName,
			&github.Organization{
				Description: new(description),
			},
		)
		if err != nil {
			// The organization exists, so returning an error would taint it and the next apply would delete and
			// recreate it. Clear the description in state instead, so the next plan shows the drift and retries.
			_ = data.Set("description", "")
			detail := fmt.Sprintf("%s\n\nThe organization is kept in state. Run terraform apply again to set the description.", err)
			if isSAMLEnforcementError(err) {
				detail = fmt.Sprintf("%s\n\nThe organization is kept in state. Authorize the token for SAML single sign-on and run terraform apply again to set the description.", err)
			}
			return append(warnings, diag.Diagnostic{
				Severity: diag.Warning,
				Summary:  fmt.Sprintf("Organization %q was created, but its description could not be set", orgName),
				Detail:   detail,
			})
		}
	}
	return warnings
}

func resourceGithubEnterpriseOrganizationRead(ctx context.Context, data *schema.ResourceData, m any) diag.Diagnostics {
	meta, _ := m.(*Owner)
	v4 := meta.v4client

	// A state of an earlier version has no additional_app_slugs_pending. Without a value, the SDK plans the
	// computed attribute as unknown, and each organization would show a change. Keep the value, or set an
	// empty list.
	if err := data.Set("additional_app_slugs_pending", additionalAppsPendingValue(data)); err != nil {
		return diag.FromErr(err)
	}

	var query struct {
		Node struct {
			Organization struct {
				ID          githubv4.ID
				DatabaseId  githubv4.Int
				Name        githubv4.String
				Login       githubv4.String
				Description githubv4.String
			} `graphql:"... on Organization"`
		} `graphql:"node(id: $id)"`
	}

	err := v4.Query(ctx, &query, map[string]any{"id": data.Id()})
	if err != nil {
		if strings.Contains(err.Error(), "Could not resolve to a node with the global id") {
			tflog.Info(ctx, "Removing organization from state because it no longer exists in GitHub", map[string]any{"id": data.Id()})
			data.SetId("")
			return nil
		}
		return diag.FromErr(err)
	}

	err = data.Set("name", query.Node.Organization.Login)
	if err != nil {
		return diag.FromErr(err)
	}

	if query.Node.Organization.Name != query.Node.Organization.Login {
		err = data.Set("display_name", query.Node.Organization.Name)
		if err != nil {
			return diag.FromErr(err)
		}
	}

	err = data.Set("database_id", query.Node.Organization.DatabaseId)
	if err != nil {
		return diag.FromErr(err)
	}

	err = data.Set("description", query.Node.Organization.Description)
	if err != nil {
		return diag.FromErr(err)
	}

	orgName := string(query.Node.Organization.Login)

	if meta.appSource != nil {
		installationID, err := organizationInstallationID(ctx, meta, orgName)
		if suspended, ok := errors.AsType[*appInstallationSuspendedError](err); ok {
			// Like a missing installation: keep the organization-level fields as they are in state.
			return diag.Diagnostics{{
				Severity: diag.Warning,
				Summary:  fmt.Sprintf("The GitHub App installation on organization %q is suspended", orgName),
				Detail:   suspended.Error() + ". admin_logins and billing_email are not refreshed.",
			}}
		}
		if err != nil {
			return diag.FromErr(err)
		}
		if err := data.Set("app_installation_id", installationID); err != nil {
			return diag.FromErr(err)
		}
		if installationID == 0 {
			// Without an installation the organization-level fields cannot be read. Keep them as they are in
			// state; Update finishes the setup only when app_setup_pending is set.
			detail := fmt.Sprintf("admin_logins and billing_email are not refreshed. Install the GitHub App on organization %q to manage it with this resource.", orgName)
			if data.Get("app_setup_pending").(bool) {
				detail = "admin_logins and billing_email are not refreshed. The next terraform apply installs the app and finishes the setup."
			}
			return diag.Diagnostics{{
				Severity: diag.Warning,
				Summary:  fmt.Sprintf("The GitHub App is not installed on organization %q", orgName),
				Detail:   detail,
			}}
		}
	}

	orgV3, orgV4, err := organizationClients(ctx, meta, orgName)
	if err != nil {
		return diag.FromErr(err)
	}

	adminLogins, err := readOrganizationAdmins(ctx, orgV4, data.Id(), meta.maxPerPage)
	if err != nil {
		return diag.FromErr(err)
	}

	err = data.Set("admin_logins", schema.NewSet(schema.HashString, adminLogins))
	if err != nil {
		return diag.FromErr(err)
	}

	billingEmail, err := readOrganizationBillingEmail(ctx, meta, orgV3, orgName, data.Id())
	if err != nil {
		return diag.FromErr(err)
	}

	return diag.FromErr(data.Set("billing_email", billingEmail))
}

// readOrganizationBillingEmail reads the billing email of the organization. The GraphQL field
// organizationBillingEmail is not available to app installations, so a GitHub App reads it with REST. A token
// keeps using GraphQL, so the permissions it needs do not change.
func readOrganizationBillingEmail(ctx context.Context, meta *Owner, orgV3 *github.Client, orgName, orgId string) (string, error) {
	if meta.appSource != nil {
		org, _, err := orgV3.Organizations.Get(ctx, orgName)
		if err != nil {
			return "", err
		}
		// GitHub leaves the field out when the caller may not see it. Setting an empty value would plan a
		// change on every run, so fail with the cause instead and keep the state.
		if org.BillingEmail == nil {
			return "", fmt.Errorf("GitHub did not return the billing email of organization %q; the GitHub App needs the \"Administration\" organization permission", orgName)
		}
		return org.GetBillingEmail(), nil
	}

	var query struct {
		Node struct {
			Organization struct {
				OrganizationBillingEmail githubv4.String
			} `graphql:"... on Organization"`
		} `graphql:"node(id: $id)"`
	}

	err := meta.v4client.Query(ctx, &query, map[string]any{"id": orgId})
	if err != nil {
		return "", err
	}
	return string(query.Node.Organization.OrganizationBillingEmail), nil
}

func readOrganizationAdmins(ctx context.Context, v4 *githubv4.Client, orgId string, perPage int) ([]any, error) {
	var query struct {
		Node struct {
			Organization struct {
				MembersWithRole struct {
					Edges []struct {
						User struct {
							Login githubv4.String
						} `graphql:"node"`
						Role githubv4.String
					} `graphql:"edges"`
					PageInfo PageInfo
				} `graphql:"membersWithRole(first:$first, after:$cursor)"`
			} `graphql:"... on Organization"`
		} `graphql:"node(id: $id)"`
	}

	variables := map[string]any{
		"id":     orgId,
		"first":  githubv4.Int(perPage),
		"cursor": (*githubv4.String)(nil),
	}

	var adminLogins []any

	for {
		err := v4.Query(ctx, &query, variables)
		if err != nil {
			return nil, err
		}

		for _, v := range query.Node.Organization.MembersWithRole.Edges {
			if v.Role == "ADMIN" {
				adminLogins = append(adminLogins, string(v.User.Login))
			}
		}

		if !query.Node.Organization.MembersWithRole.PageInfo.HasNextPage {
			break
		}

		variables["cursor"] = new(query.Node.Organization.MembersWithRole.PageInfo.EndCursor)
	}

	return adminLogins, nil
}

func resourceGithubEnterpriseOrganizationDelete(ctx context.Context, data *schema.ResourceData, m any) diag.Diagnostics {
	meta, _ := m.(*Owner)
	ctx = context.WithValue(ctx, ctxId, data.Id())
	orgName := data.Get("name").(string)

	if meta.appSource != nil {
		if data.Get("app_setup_pending").(bool) {
			// This resource created the organization but could not install the app yet. The app can only
			// delete the organization through an installation on it, so finish installing it first.
			if _, err := ensureAppOnOrganization(ctx, meta, data.Get("enterprise_id").(string), orgName, defaultInstallationPoll); err != nil {
				return diag.FromErr(err)
			}
		} else if err := requireAppOnOrganization(ctx, meta, orgName); err != nil {
			return diag.FromErr(err)
		}
	}

	v3, _, err := organizationClients(ctx, meta, orgName)
	if err != nil {
		return diag.FromErr(err)
	}

	_, err = v3.Organizations.Delete(ctx, orgName)

	// We expect the delete to return with a 202 Accepted error so ignore those
	acceptedError := &github.AcceptedError{}
	if err == nil || errors.As(err, &acceptedError) {
		// The installation is gone with the organization. A replacement with the same name in this run
		// must not reuse the cached client.
		forgetOrganizationClients(meta, orgName)
		return nil
	}

	return diag.FromErr(err)
}

// resourceGithubEnterpriseOrganizationImport resolves the organization ID. Terraform reads the resource
// after the import.
func resourceGithubEnterpriseOrganizationImport(ctx context.Context, data *schema.ResourceData, m any) ([]*schema.ResourceData, error) {
	meta, _ := m.(*Owner)
	parts := strings.Split(data.Id(), "/")
	if len(parts) != 2 {
		return nil, fmt.Errorf("invalid ID specified: supplied ID must be written as <enterprise_slug>/<org_name>")
	}
	enterpriseSlug, orgName := parts[0], parts[1]

	v4 := meta.v4client

	enterpriseId, err := getEnterpriseID(ctx, v4, enterpriseSlug)
	if err != nil {
		return nil, err
	}

	// An enterprise app installation cannot resolve organizations by login, only through the enterprise.
	orgId, err := getOrganizationId(ctx, v4, orgName)
	if err != nil {
		var enterpriseErr error
		orgId, enterpriseErr = getEnterpriseOrganizationId(ctx, v4, enterpriseSlug, orgName)
		if enterpriseErr != nil {
			return nil, errors.Join(err, enterpriseErr)
		}
	}

	if meta.appSource != nil {
		if err := requireAppOnOrganization(ctx, meta, orgName); err != nil {
			return nil, err
		}
	}

	data.SetId(orgId)
	if err := data.Set("enterprise_id", enterpriseId); err != nil {
		return nil, err
	}
	if err := data.Set("name", orgName); err != nil {
		return nil, err
	}

	return []*schema.ResourceData{data}, nil
}

func getOrganizationId(ctx context.Context, v4 *githubv4.Client, orgName string) (string, error) {
	var query struct {
		Organization struct {
			Id githubv4.String
		} `graphql:"organization(login: $orgName)"`
	}

	err := v4.Query(ctx, &query, map[string]any{"orgName": githubv4.String(orgName)})
	if err != nil {
		return "", err
	}
	return string(query.Organization.Id), nil
}

func getEnterpriseOrganizationId(ctx context.Context, v4 *githubv4.Client, enterpriseSlug, orgName string) (string, error) {
	// The query argument is a search, not an exact match: "foo" also returns "foo-bar", in any order.
	// Page through all results and compare the login exactly.
	var query struct {
		Enterprise struct {
			Organizations struct {
				Nodes []struct {
					Id    githubv4.String
					Login githubv4.String
				}
				PageInfo struct {
					HasNextPage githubv4.Boolean
					EndCursor   githubv4.String
				}
			} `graphql:"organizations(first: 100, after: $cursor, query: $orgName)"`
		} `graphql:"enterprise(slug: $slug)"`
	}

	variables := map[string]any{
		"slug":    githubv4.String(enterpriseSlug),
		"orgName": githubv4.String(orgName),
		"cursor":  (*githubv4.String)(nil),
	}

	for {
		err := v4.Query(ctx, &query, variables)
		if err != nil {
			return "", err
		}

		for _, node := range query.Enterprise.Organizations.Nodes {
			// Logins are case-insensitive, but "foo" must still not match "foo-bar".
			if strings.EqualFold(string(node.Login), orgName) {
				return string(node.Id), nil
			}
		}

		if !query.Enterprise.Organizations.PageInfo.HasNextPage {
			break
		}
		variables["cursor"] = new(query.Enterprise.Organizations.PageInfo.EndCursor)
	}

	return "", fmt.Errorf("organization %q not found in enterprise %q", orgName, enterpriseSlug)
}

func updateDescription(ctx context.Context, data *schema.ResourceData, v3 *github.Client) error {
	orgName := data.Get("name").(string)
	oldDesc, newDesc := stringChanges(data.GetChange("description"))

	if oldDesc != newDesc {
		_, _, err := v3.Organizations.Edit(
			ctx,
			orgName,
			&github.Organization{
				Description: new(newDesc),
			},
		)
		if err != nil {
			if isSAMLEnforcementError(err) {
				// Reset state to old value so next plan shows drift
				tflog.Warn(ctx, "Could not update description due to SAML enforcement. Authorize the PAT and run apply again.", map[string]any{"org_name": orgName})
				_ = data.Set("description", oldDesc)
				return nil
			}
			return err
		}
	}
	return nil
}

func updateDisplayName(ctx context.Context, data *schema.ResourceData, v4 *github.Client) error {
	orgName := data.Get("name").(string)
	oldDisplayName, newDisplayName := stringChanges(data.GetChange("display_name"))

	if oldDisplayName != newDisplayName {
		_, _, err := v4.Organizations.Edit(
			ctx,
			orgName,
			&github.Organization{
				Name: new(newDisplayName),
			},
		)
		if err != nil {
			if isSAMLEnforcementError(err) {
				// Reset state to old value so next plan shows drift
				tflog.Warn(ctx, "Could not update display_name due to SAML enforcement. Authorize the PAT and run apply again.", map[string]any{"org_name": orgName})
				_ = data.Set("display_name", oldDisplayName)
				return nil
			}
			return err
		}
	}
	return nil
}

func removeUsers(ctx context.Context, v3 *github.Client, toRemove []any, orgName string) error {
	for _, user := range toRemove {
		err := removeUser(ctx, v3, user.(string), orgName)
		if err != nil {
			return err
		}
	}
	return nil
}

// removeUser takes the owner role from the user. The user stays a member of the organization: admin_logins
// manages the owner role, not the membership. The membership comes from teams and, with Enterprise Managed
// Users, from the identity provider. Removing it would also remove the access of the user to the repositories
// of the organization, for example when the user is in no team yet.
func removeUser(ctx context.Context, v3 *github.Client, user, orgName string) error {
	_, _, err := v3.Organizations.EditOrgMembership(ctx, user, orgName, &github.Membership{Role: new("member")})
	if err != nil {
		return fmt.Errorf("could not change owner %q of organization %q to a member: %w", user, orgName, err)
	}
	return nil
}

// Owners are looked up and removed through the organization clients (v3, v4). How they are added depends on
// the authentication, see addUsers.
func updateAdminList(ctx context.Context, data *schema.ResourceData, meta *Owner, orgName string, v3 *github.Client, v4 *githubv4.Client) error {
	oldSet, newSet := setChanges(data.GetChange("admin_logins"))
	toRemove := oldSet.Difference(newSet).List()
	toAdd := newSet.Difference(oldSet).List()

	err := addUsers(ctx, data, meta, orgName, v3, v4, toAdd)
	if err != nil {
		return err
	}

	return removeUsers(ctx, v3, toRemove, orgName)
}

// addUsers adds the users as owners of the organization. With a token this uses the enterprise mutation
// addEnterpriseOrganizationMember. GitHub does not document that mutation as available to GitHub Apps, so a
// GitHub App sets the membership through its installation on the organization instead, which needs the
// "Members" organization permission. Outside Enterprise Managed Users this sends an invitation.
func addUsers(ctx context.Context, data *schema.ResourceData, meta *Owner, orgName string, v3 *github.Client, v4 *githubv4.Client, toAdd []any) error {
	if meta.appSource != nil {
		for _, v := range toAdd {
			user, _ := v.(string)
			if user == "" {
				// An empty user would edit the membership of the authenticated app instead.
				return fmt.Errorf("admin_logins must not contain an empty login")
			}
			_, _, err := v3.Organizations.EditOrgMembership(ctx, user, orgName, &github.Membership{Role: new("admin")})
			if err != nil {
				return fmt.Errorf("could not make %q an owner of organization %q: %w", user, orgName, err)
			}
		}
		return nil
	}

	if len(toAdd) != 0 {
		var mutate struct {
			AddEnterpriseOrganizationMember struct {
				Ignored string `graphql:"clientMutationId"`
			} `graphql:"addEnterpriseOrganizationMember(input: $input)"`
		}

		adminRole := githubv4.OrganizationMemberRoleAdmin
		userIds, err := getUserIds(ctx, v4, toAdd)
		if err != nil {
			return err
		}

		input := githubv4.AddEnterpriseOrganizationMemberInput{
			EnterpriseID:   data.Get("enterprise_id"),
			OrganizationID: data.Id(),
			UserIDs:        userIds,
			Role:           &adminRole,
		}

		err = meta.v4client.Mutate(ctx, &mutate, input, nil)
		if err != nil {
			return err
		}
	}

	return nil
}

// billingEmailOnlyAtCreate suppresses a change of billing_email for an organization that exists. The
// billing email is set only when the organization is created.
func billingEmailOnlyAtCreate(_, _, _ string, data *schema.ResourceData) bool {
	return data.Id() != ""
}

func resourceGithubEnterpriseOrganizationUpdate(ctx context.Context, data *schema.ResourceData, m any) diag.Diagnostics {
	meta, _ := m.(*Owner)
	orgName := data.Get("name").(string)

	if meta.appSource != nil {
		// The plan always sets app_setup_pending to false, so check the value in state.
		pending, _ := data.GetChange("app_setup_pending")
		var err error
		if pending.(bool) {
			// Finish the setup of an organization this resource created; app_setup_pending is only set by
			// Create, never for an existing organization. This also installs the additional apps.
			err = finishAppSetup(ctx, data, meta)
		} else {
			err = requireAppOnOrganization(ctx, meta, orgName)
		}
		if err != nil {
			// On error the SDK stores the planned values, which would record app_setup_pending = false and
			// settings that were not applied. Keep the previous state instead, so the next apply retries.
			data.Partial(true)
			return diag.FromErr(err)
		}
	}

	v3, v4, err := organizationClients(ctx, meta, orgName)
	if err != nil {
		return diag.FromErr(err)
	}

	err = updateDisplayName(ctx, data, v3)
	if err != nil {
		return diag.FromErr(err)
	}

	err = updateDescription(ctx, data, v3)
	if err != nil {
		return diag.FromErr(err)
	}

	// billing_email is not updated: it is set only when the organization is created.
	if err := updateAdminList(ctx, data, meta, orgName, v3, v4); err != nil {
		return diag.FromErr(err)
	}

	if meta.appSource == nil {
		if data.HasChange("additional_app_slugs") {
			return additionalAppsWithTokenWarning(data)
		}
		return nil
	}

	// The additional apps come last, so that a failed install does not stop the other changes. On error,
	// additional_app_slugs_pending records the apps that are not installed: the SDK stores the planned set of
	// additional_app_slugs also after an error, so the next plan would not show a change without it.
	if data.HasChange("additional_app_slugs") || len(additionalAppsPending(data)) > 0 {
		missing, err := installAdditionalApps(ctx, data, meta, orgName)
		if err != nil {
			if setErr := data.Set("additional_app_slugs_pending", missing); setErr != nil {
				return diag.FromErr(errors.Join(err, setErr))
			}
			return diag.FromErr(err)
		}
	}
	if err := data.Set("additional_app_slugs_pending", []string{}); err != nil {
		return diag.FromErr(err)
	}
	return nil
}

func getUserIds(ctx context.Context, v4 *githubv4.Client, loginNames []any) ([]githubv4.ID, error) {
	var query struct {
		User struct {
			ID githubv4.String
		} `graphql:"user(login: $login)"`
	}

	var ret []githubv4.ID

	for _, l := range loginNames {
		err := v4.Query(ctx, &query, map[string]any{"login": githubv4.String(l.(string))})
		if err != nil {
			return nil, err
		}
		ret = append(ret, query.User.ID)
	}
	return ret, nil
}

func stringChanges(oldValue, newValue any) (string, string) {
	oldString, _ := oldValue.(string)
	newString, _ := newValue.(string)

	return oldString, newString
}

func setChanges(oldValue, newValue any) (*schema.Set, *schema.Set) {
	oldSet, _ := oldValue.(*schema.Set)
	newSet, _ := newValue.(*schema.Set)

	if oldSet == nil {
		oldSet = schema.NewSet(schema.HashString, nil)
	}

	if newSet == nil {
		newSet = schema.NewSet(schema.HashString, nil)
	}

	return oldSet, newSet
}
