package github

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/go-cty/cty/msgpack"
	"github.com/hashicorp/terraform-plugin-go/tfprotov5"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
)

// grpcOrganization runs github_enterprise_organization through the gRPC server of the SDK, as OpenTofu does.
// The gRPC server changes the result of an apply: for a set it returns the planned value, also after an
// error. Tests of Resource.Apply alone do not show this.
type grpcOrganization struct {
	t      *testing.T
	server tfprotov5.ProviderServer
	ty     cty.Type
}

func newGRPCOrganization(t *testing.T, meta *Owner) *grpcOrganization {
	t.Helper()
	p := &schema.Provider{ResourcesMap: map[string]*schema.Resource{"github_enterprise_organization": resourceGithubEnterpriseOrganization()}}
	p.SetMeta(meta)
	return &grpcOrganization{
		t:      t,
		server: schema.NewGRPCProviderServer(p),
		ty:     p.ResourcesMap["github_enterprise_organization"].CoreConfigSchema().ImpliedType(),
	}
}

func (g *grpcOrganization) encode(v cty.Value) *tfprotov5.DynamicValue {
	g.t.Helper()
	b, err := msgpack.Marshal(v, g.ty)
	if err != nil {
		g.t.Fatalf("encode: %s", err)
	}
	return &tfprotov5.DynamicValue{MsgPack: b}
}

func (g *grpcOrganization) decode(v *tfprotov5.DynamicValue) cty.Value {
	g.t.Helper()
	out, err := msgpack.Unmarshal(v.MsgPack, g.ty)
	if err != nil {
		g.t.Fatalf("decode: %s", err)
	}
	return out
}

// existing returns the state of some-awesome-org with the provider app installed and the given apps.
func (g *grpcOrganization) existing(apps ...string) cty.Value {
	g.t.Helper()
	attrs := map[string]string{
		"id":                             "O_kgDOCg7Zxw",
		"enterprise_id":                  "E_kgDNAbc",
		"name":                           "some-awesome-org",
		"billing_email":                  "octocat@octo.cat",
		"admin_logins.#":                 "1",
		"admin_logins.1":                 "octocat",
		"app_setup_pending":              "false",
		"app_installation_id":            "42",
		"additional_app_slugs.#":         "0",
		"additional_app_slugs_pending.#": "0",
	}
	state, err := schema.StateValueFromInstanceState(&terraform.InstanceState{ID: "O_kgDOCg7Zxw", Attributes: attrs}, g.ty)
	if err != nil {
		g.t.Fatalf("state: %s", err)
	}
	m := state.AsValueMap()
	m["admin_logins"] = cty.SetVal([]cty.Value{cty.StringVal("octocat")})
	m["additional_app_slugs"] = stringSet(apps)
	return cty.ObjectVal(m)
}

// config returns the configuration of some-awesome-org with the apps and the client IDs.
func (g *grpcOrganization) config(apps []string, clientIDs map[string]string) cty.Value {
	m := map[string]cty.Value{}
	for name, attr := range g.ty.AttributeTypes() {
		m[name] = cty.NullVal(attr)
	}
	m["enterprise_id"] = cty.StringVal("E_kgDNAbc")
	m["name"] = cty.StringVal("some-awesome-org")
	m["billing_email"] = cty.StringVal("octocat@octo.cat")
	m["admin_logins"] = cty.SetVal([]cty.Value{cty.StringVal("octocat")})
	m["additional_app_slugs"] = stringSet(apps)
	if len(clientIDs) > 0 {
		ids := map[string]cty.Value{}
		for slug, id := range clientIDs {
			ids[slug] = cty.StringVal(id)
		}
		m["additional_app_client_ids"] = cty.MapVal(ids)
	}
	return cty.ObjectVal(m)
}

func stringSet(values []string) cty.Value {
	if len(values) == 0 {
		return cty.SetValEmpty(cty.String)
	}
	out := make([]cty.Value, 0, len(values))
	for _, v := range values {
		out = append(out, cty.StringVal(v))
	}
	return cty.SetVal(out)
}

// planAndApply plans the configuration against the prior state, and applies the plan. It returns the planned
// value, the new state and the diagnostics of the apply.
func (g *grpcOrganization) planAndApply(prior, config cty.Value) (cty.Value, cty.Value, []*tfprotov5.Diagnostic) {
	g.t.Helper()
	// The proposed new state, as OpenTofu makes it: the configuration, and the prior values of the computed
	// attributes.
	proposed := prior.AsValueMap()
	for name, v := range config.AsValueMap() {
		if !v.IsNull() || name == "additional_app_client_ids" || name == "description" || name == "display_name" {
			proposed[name] = v
		}
	}
	ctx := context.Background()
	plan, err := g.server.PlanResourceChange(ctx, &tfprotov5.PlanResourceChangeRequest{
		TypeName:         "github_enterprise_organization",
		PriorState:       g.encode(prior),
		ProposedNewState: g.encode(cty.ObjectVal(proposed)),
		Config:           g.encode(config),
	})
	if err != nil {
		g.t.Fatalf("plan: %s", err)
	}
	for _, d := range plan.Diagnostics {
		if d.Severity == tfprotov5.DiagnosticSeverityError {
			g.t.Fatalf("plan: %s: %s", d.Summary, d.Detail)
		}
	}
	apply, err := g.server.ApplyResourceChange(ctx, &tfprotov5.ApplyResourceChangeRequest{
		TypeName:       "github_enterprise_organization",
		PriorState:     g.encode(prior),
		PlannedState:   plan.PlannedState,
		Config:         g.encode(config),
		PlannedPrivate: plan.PlannedPrivate,
	})
	if err != nil {
		g.t.Fatalf("apply: %s", err)
	}
	return g.decode(plan.PlannedState), g.decode(apply.NewState), apply.Diagnostics
}

func pendingApps(t *testing.T, state cty.Value) []string {
	t.Helper()
	v := state.GetAttr("additional_app_slugs_pending")
	if v.IsNull() || !v.IsKnown() {
		return nil
	}
	var out []string
	for _, e := range v.AsValueSlice() {
		out = append(out, e.AsString())
	}
	return out
}

func diagSummaries(diags []*tfprotov5.Diagnostic) string {
	var out []string
	for _, d := range diags {
		out = append(out, d.Summary)
	}
	return strings.Join(out, "; ")
}

// newAppsHandler serves the APIs of an update of some-awesome-org: the installation of the provider app, the
// organization, the members, and the enterprise installations. installStatus is the status of an install
// request. lookups records the slugs that were read with GET /apps/{slug}.
func newAppsHandler(t *testing.T, installStatus *int) (*http.ServeMux, *[]string, *[]string) {
	t.Helper()
	mux, installs := newAdditionalAppsHandler(t, `[{"id":1,"app_slug":"provider-app"},{"id":2,"app_slug":"plan-app"}]`, http.StatusCreated)
	var lookups []string
	// Replace the install endpoint, to change its status during a test.
	mux2 := http.NewServeMux()
	mux2.HandleFunc("/enterprises/octo-enterprise/apps/organizations/some-awesome-org/installations", func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodPost {
			*installs = append(*installs, mustRead(req.Body))
			w.WriteHeader(*installStatus)
			mustWrite(w, `{"id":7}`)
			return
		}
		mux.ServeHTTP(w, req)
	})
	mux2.HandleFunc("/apps/", func(w http.ResponseWriter, req *http.Request) {
		slug := strings.TrimPrefix(req.URL.Path, "/apps/")
		lookups = append(lookups, slug)
		if slug == "private-app" {
			w.WriteHeader(http.StatusNotFound)
			mustWrite(w, `{"message":"Not Found"}`)
			return
		}
		mustWrite(w, `{"slug":"`+slug+`","client_id":"Iv23lookup"}`)
	})
	mux2.Handle("/", mux)
	return mux2, installs, &lookups
}

// A failed install records the app in additional_app_slugs_pending. The next plan shows a change, and the next
// apply installs the app and clears the list. Before 6.13.7, the state stored the planned set, and the next plan
// showed no change: the app was never installed (2026-12-18).
func TestResourceGithubEnterpriseOrganizationAdditionalAppsRetryAfterFailure(t *testing.T) {
	t.Parallel()

	status := http.StatusUnprocessableEntity
	mux, installs, _ := newAppsHandler(t, &status)
	meta, _ := newEnterpriseAppMeta(mux)
	g := newGRPCOrganization(t, meta)
	config := g.config([]string{"plan-app", "new-app"}, nil)

	// The install fails.
	planned, state, diags := g.planAndApply(g.existing("plan-app"), config)
	if planned.GetAttr("additional_app_slugs_pending").IsKnown() {
		t.Errorf("planned additional_app_slugs_pending = %#v, want unknown (known after apply)", planned.GetAttr("additional_app_slugs_pending"))
	}
	if !strings.Contains(diagSummaries(diags), `could not install GitHub App "new-app"`) {
		t.Fatalf("diagnostics = %q, want the install error", diagSummaries(diags))
	}
	if got := pendingApps(t, state); len(got) != 1 || got[0] != "new-app" {
		t.Fatalf("additional_app_slugs_pending = %v, want [new-app]", got)
	}

	// The next plan shows a change, also without a change of the configuration, and the apply installs the app.
	status = http.StatusCreated
	planned, state, diags = g.planAndApply(state, config)
	if planned.GetAttr("additional_app_slugs_pending").IsKnown() {
		t.Errorf("the plan after a failed install shows no change")
	}
	if len(diags) != 0 {
		t.Fatalf("diagnostics = %q", diagSummaries(diags))
	}
	if got := pendingApps(t, state); len(got) != 0 {
		t.Errorf("additional_app_slugs_pending = %v, want []", got)
	}
	if len(*installs) != 2 || !strings.Contains((*installs)[1], `"client_id":"Iv23lookup"`) {
		t.Errorf("install requests = %v, want two for new-app", *installs)
	}

	// Then the plan shows no change.
	planned, _, diags = g.planAndApply(state, config)
	if !planned.GetAttr("additional_app_slugs_pending").IsKnown() || len(diags) != 0 {
		t.Errorf("expected no change after the install, planned %#v", planned.GetAttr("additional_app_slugs_pending"))
	}
	if len(*installs) != 2 {
		t.Errorf("install requests = %d, want 2", len(*installs))
	}
}

// With a client ID in additional_app_client_ids, the provider does not read the app by its slug.
func TestResourceGithubEnterpriseOrganizationAdditionalAppsUseClientID(t *testing.T) {
	t.Parallel()

	status := http.StatusCreated
	mux, installs, lookups := newAppsHandler(t, &status)
	meta, _ := newEnterpriseAppMeta(mux)
	g := newGRPCOrganization(t, meta)

	_, state, diags := g.planAndApply(g.existing("plan-app"), g.config([]string{"plan-app", "private-app"}, map[string]string{"private-app": "Iv23fromconfig"}))
	if len(diags) != 0 {
		t.Fatalf("diagnostics = %q", diagSummaries(diags))
	}
	if len(*lookups) != 0 {
		t.Errorf("lookups = %v, want none", *lookups)
	}
	if len(*installs) != 1 || !strings.Contains((*installs)[0], `"client_id":"Iv23fromconfig"`) || !strings.Contains((*installs)[0], `"repository_selection":"none"`) {
		t.Errorf("install requests = %v", *installs)
	}
	if got := pendingApps(t, state); len(got) != 0 {
		t.Errorf("additional_app_slugs_pending = %v, want []", got)
	}
}

// An enterprise-owned private app is not found by its slug. The error tells to set its client ID, and the app
// stays pending.
func TestResourceGithubEnterpriseOrganizationAdditionalAppsPrivateAppNeedsClientID(t *testing.T) {
	t.Parallel()

	status := http.StatusCreated
	mux, installs, _ := newAppsHandler(t, &status)
	meta, _ := newEnterpriseAppMeta(mux)
	g := newGRPCOrganization(t, meta)

	_, state, diags := g.planAndApply(g.existing("plan-app"), g.config([]string{"plan-app", "private-app"}, nil))
	if !strings.Contains(diagSummaries(diags), "additional_app_client_ids") {
		t.Errorf("diagnostics = %q, want a hint to additional_app_client_ids", diagSummaries(diags))
	}
	if len(*installs) != 0 {
		t.Errorf("install requests = %v, want none", *installs)
	}
	if got := pendingApps(t, state); len(got) != 1 || got[0] != "private-app" {
		t.Errorf("additional_app_slugs_pending = %v, want [private-app]", got)
	}
}

// The additional apps come after the other changes: a failed install does not stop a change of the description.
func TestResourceGithubEnterpriseOrganizationAdditionalAppsAfterOtherChanges(t *testing.T) {
	t.Parallel()

	status := http.StatusUnprocessableEntity
	mux, _, _ := newAppsHandler(t, &status)
	var edits []string
	outer := http.NewServeMux()
	outer.HandleFunc("/orgs/some-awesome-org", func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodPatch {
			edits = append(edits, mustRead(req.Body))
		}
		mustWrite(w, `{"login":"some-awesome-org"}`)
	})
	outer.Handle("/", mux)
	meta, _ := newEnterpriseAppMeta(outer)
	g := newGRPCOrganization(t, meta)

	config := g.config([]string{"plan-app", "new-app"}, nil)
	m := config.AsValueMap()
	m["description"] = cty.StringVal("New description")
	_, state, diags := g.planAndApply(g.existing("plan-app"), cty.ObjectVal(m))
	if !strings.Contains(diagSummaries(diags), `could not install GitHub App "new-app"`) {
		t.Fatalf("diagnostics = %q, want the install error", diagSummaries(diags))
	}
	if len(edits) != 1 || !strings.Contains(edits[0], "New description") {
		t.Errorf("organization edits = %v, want the new description", edits)
	}
	if got := pendingApps(t, state); len(got) != 1 || got[0] != "new-app" {
		t.Errorf("additional_app_slugs_pending = %v, want [new-app]", got)
	}
}

// A state of an earlier version has no additional_app_slugs_pending. Read sets an empty list, so that the plan
// after the upgrade shows no change.
func TestResourceGithubEnterpriseOrganizationReadSetsEmptyPendingApps(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/graphql", func(w http.ResponseWriter, req *http.Request) {
		body := mustRead(req.Body)
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(body, "membersWithRole") {
			mustWrite(w, `{"data":{"node":{"membersWithRole":{"edges":[{"node":{"login":"octocat"},"role":"ADMIN"}],"pageInfo":{"hasNextPage":false,"endCursor":""}}}}}`)
			return
		}
		mustWrite(w, `{"data":{"node":{"id":"O_kgDOCg7Zxw","databaseId":168828871,"name":"some-awesome-org","login":"some-awesome-org","description":""}}}`)
	})
	mux.HandleFunc("/orgs/some-awesome-org/installation", func(w http.ResponseWriter, req *http.Request) {
		mustWrite(w, `{"id":42}`)
	})
	mux.HandleFunc("/orgs/some-awesome-org", func(w http.ResponseWriter, req *http.Request) {
		mustWrite(w, `{"login":"some-awesome-org","billing_email":"octocat@octo.cat"}`)
	})
	meta, _ := newEnterpriseAppMeta(mux)

	state := &terraform.InstanceState{ID: "O_kgDOCg7Zxw", Attributes: map[string]string{
		"id":                "O_kgDOCg7Zxw",
		"enterprise_id":     "E_kgDNAbc",
		"name":              "some-awesome-org",
		"billing_email":     "octocat@octo.cat",
		"admin_logins.#":    "1",
		"admin_logins.1":    "octocat",
		"app_setup_pending": "false",
	}}
	r := resourceGithubEnterpriseOrganization()
	newState, diags := r.RefreshWithoutUpgrade(context.Background(), state, meta)
	if diags.HasError() {
		t.Fatalf("refresh: %v", diags)
	}
	if got := newState.Attributes["additional_app_slugs_pending.#"]; got != "0" {
		t.Errorf("additional_app_slugs_pending.# = %q, want 0", got)
	}
	diff, err := r.SimpleDiff(context.Background(), newState, terraform.NewResourceConfigRaw(map[string]any{
		"enterprise_id": "E_kgDNAbc",
		"name":          "some-awesome-org",
		"billing_email": "octocat@octo.cat",
		"admin_logins":  []any{"octocat"},
	}), meta)
	if err != nil {
		t.Fatalf("diff: %s", err)
	}
	if diff != nil && len(diff.Attributes) != 0 {
		t.Errorf("expected no change after the upgrade, got %v", diff.Attributes)
	}
}
