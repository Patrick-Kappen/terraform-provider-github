package github

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-github/v92/github"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
)

// fakeEnterpriseRulesets is an in-memory version of the enterprise ruleset API. It stores the request body
// of a create or an update, adds the fields that GitHub adds, and returns it on a read.
type fakeEnterpriseRulesets struct {
	mu       sync.Mutex
	rulesets map[int64]map[string]any
	nextID   int64
	calls    []string
	// bypassActorsOnRead changes the bypass actors in a read: "" returns them, "omit" leaves out the field, as
	// GitHub does for a caller that may not see them, and "empty" returns an empty list.
	bypassActorsOnRead string
}

func newFakeEnterpriseRulesets(t *testing.T) (*fakeEnterpriseRulesets, *http.ServeMux) {
	t.Helper()

	f := &fakeEnterpriseRulesets{rulesets: map[int64]map[string]any{}, nextID: 101}
	mux := http.NewServeMux()
	mux.HandleFunc("/enterprises/octo-enterprise/rulesets", func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodPost {
			t.Errorf("unexpected method %s", req.Method)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.calls = append(f.calls, "create")
		id := f.nextID
		f.nextID++
		f.store(t, w, id, mustRead(req.Body), http.StatusCreated)
	})
	mux.HandleFunc("/enterprises/octo-enterprise/rulesets/", func(w http.ResponseWriter, req *http.Request) {
		var id int64
		if _, err := fmt.Sscanf(strings.TrimPrefix(req.URL.Path, "/enterprises/octo-enterprise/rulesets/"), "%d", &id); err != nil {
			t.Errorf("unexpected path %s", req.URL.Path)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		ruleset, ok := f.rulesets[id]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			mustWrite(w, `{"message":"Not Found"}`)
			return
		}
		switch req.Method {
		case http.MethodGet:
			f.calls = append(f.calls, "read")
			w.Header().Set("ETag", `"etag-1"`)
			out := maps.Clone(ruleset)
			switch f.bypassActorsOnRead {
			case "omit":
				delete(out, "bypass_actors")
			case "empty":
				out["bypass_actors"] = []any{}
			}
			body, _ := json.Marshal(out)
			mustWrite(w, string(body))
		case http.MethodPut:
			f.calls = append(f.calls, "update")
			f.store(t, w, id, mustRead(req.Body), http.StatusOK)
		case http.MethodDelete:
			f.calls = append(f.calls, "delete")
			delete(f.rulesets, id)
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected method %s", req.Method)
		}
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, req *http.Request) {
		t.Errorf("unexpected call: %s %s", req.Method, req.URL.Path)
	})
	return f, mux
}

func (f *fakeEnterpriseRulesets) store(t *testing.T, w http.ResponseWriter, id int64, body string, status int) {
	t.Helper()
	var ruleset map[string]any
	if err := json.Unmarshal([]byte(body), &ruleset); err != nil {
		t.Errorf("request body is not JSON: %s", err)
		return
	}
	ruleset["id"] = id
	ruleset["node_id"] = fmt.Sprintf("RRS_%d", id)
	ruleset["source_type"] = "Enterprise"
	ruleset["source"] = "octo-enterprise"
	f.rulesets[id] = ruleset
	w.WriteHeader(status)
	out, _ := json.Marshal(ruleset)
	mustWrite(w, string(out))
}

func newEnterpriseRulesetMeta(mux *http.ServeMux) *Owner {
	v3, _ := github.NewClient(github.WithHTTPClient(&http.Client{Transport: localRoundTripper{handler: mux}}))
	return &Owner{v3client: v3, v4client: newTestGraphQLClient(mux), maxPerPage: 100}
}

// baselineRulesetConfig is the configuration of the baseline of github-platform, for one organization, in
// evaluate mode.
func baselineRulesetConfig(enforcement string, approvals int) map[string]any {
	return map[string]any{
		"enterprise_slug": "octo-enterprise",
		"name":            "baseline",
		"target":          "branch",
		"enforcement":     enforcement,
		"bypass_actors": []any{map[string]any{
			"actor_type":  "OrganizationAdmin",
			"bypass_mode": "pull_request",
		}},
		"conditions": []any{map[string]any{
			"organization_name": []any{map[string]any{"include": []any{"octo-sandbox"}, "exclude": []any{}}},
			"repository_name":   []any{map[string]any{"include": []any{"~ALL"}, "exclude": []any{}}},
			"ref_name":          []any{map[string]any{"include": []any{"~DEFAULT_BRANCH"}, "exclude": []any{}}},
		}},
		"rules": []any{map[string]any{
			"deletion":                true,
			"non_fast_forward":        true,
			"required_linear_history": true,
			"pull_request": []any{map[string]any{
				"allowed_merge_methods":           []any{"squash"},
				"required_approving_review_count": approvals,
				"require_code_owner_review":       true,
				"dismiss_stale_reviews_on_push":   true,
			}},
		}},
	}
}

// The baseline can be created, read back without a diff, updated, and deleted, through the enterprise API.
func TestResourceGithubEnterpriseRulesetLifecycle(t *testing.T) {
	t.Parallel()

	fake, mux := newFakeEnterpriseRulesets(t)
	meta := newEnterpriseRulesetMeta(mux)
	r := resourceGithubEnterpriseRuleset()
	ctx := context.Background()

	// Create.
	config := terraform.NewResourceConfigRaw(baselineRulesetConfig("evaluate", 1))
	diff, err := r.SimpleDiff(ctx, nil, config, meta)
	if err != nil {
		t.Fatalf("diff for create: %s", err)
	}
	state, diags := r.Apply(ctx, nil, diff, meta)
	if diags.HasError() {
		t.Fatalf("create: %v", diags)
	}
	if got, want := state.ID, "octo-enterprise:101"; got != want {
		t.Errorf("id = %q, want %q", got, want)
	}

	sent := fake.rulesets[101]
	conditions, _ := json.Marshal(sent["conditions"])
	for _, want := range []string{`"organization_name":{"exclude":[],"include":["octo-sandbox"]}`, `"ref_name":{"exclude":[],"include":["~DEFAULT_BRANCH"]}`, `"repository_name":{"exclude":[],"include":["~ALL"]`} {
		if !strings.Contains(string(conditions), want) {
			t.Errorf("conditions = %s, want %s", conditions, want)
		}
	}
	if sent["enforcement"] != "evaluate" || sent["target"] != "branch" {
		t.Errorf("enforcement = %v, target = %v", sent["enforcement"], sent["target"])
	}
	rules, _ := json.Marshal(sent["rules"])
	for _, want := range []string{`"type":"deletion"`, `"type":"non_fast_forward"`, `"type":"required_linear_history"`, `"allowed_merge_methods":["squash"]`, `"required_approving_review_count":1`} {
		if !strings.Contains(string(rules), want) {
			t.Errorf("rules = %s, want %s", rules, want)
		}
	}

	// Refresh: the same configuration is not a change.
	state, diags = r.RefreshWithoutUpgrade(ctx, state, meta)
	if diags.HasError() {
		t.Fatalf("refresh: %v", diags)
	}
	diff, err = r.SimpleDiff(ctx, state, config, meta)
	if err != nil {
		t.Fatalf("diff after refresh: %s", err)
	}
	if diff != nil && len(diff.Attributes) != 0 {
		t.Fatalf("expected no changes after create and refresh, got %v", diff.Attributes)
	}

	// Update: active, 2 approvals.
	config = terraform.NewResourceConfigRaw(baselineRulesetConfig("active", 2))
	diff, err = r.SimpleDiff(ctx, state, config, meta)
	if err != nil {
		t.Fatalf("diff for update: %s", err)
	}
	if diff == nil || diff.RequiresNew() {
		t.Fatalf("expected an update in place, got %v", diff)
	}
	state, diags = r.Apply(ctx, state, diff, meta)
	if diags.HasError() {
		t.Fatalf("update: %v", diags)
	}
	if got := fake.rulesets[101]["enforcement"]; got != "active" {
		t.Errorf("enforcement after update = %v, want active", got)
	}

	// Delete.
	diff = &terraform.InstanceDiff{Destroy: true}
	if _, diags = r.Apply(ctx, state, diff, meta); diags.HasError() {
		t.Fatalf("delete: %v", diags)
	}
	if _, ok := fake.rulesets[101]; ok {
		t.Errorf("ruleset still exists after delete")
	}
	if got, want := strings.Join(fake.calls, ","), "create,read,update,read,delete"; !strings.HasPrefix(got, "create") || !strings.HasSuffix(got, "delete") || !strings.Contains(got, "update") {
		t.Errorf("calls = %s, want like %s", got, want)
	}
}

// A ruleset that was deleted outside Terraform is removed from the state on refresh.
func TestResourceGithubEnterpriseRulesetReadRemovesMissingRuleset(t *testing.T) {
	t.Parallel()

	_, mux := newFakeEnterpriseRulesets(t)
	meta := newEnterpriseRulesetMeta(mux)

	state := &terraform.InstanceState{ID: "octo-enterprise:999", Attributes: map[string]string{
		"id":              "octo-enterprise:999",
		"enterprise_slug": "octo-enterprise",
		"ruleset_id":      "999",
		"name":            "baseline",
		"target":          "branch",
		"enforcement":     "active",
	}}
	newState, diags := resourceGithubEnterpriseRuleset().RefreshWithoutUpgrade(context.Background(), state, meta)
	if diags.HasError() {
		t.Fatalf("refresh: %v", diags)
	}
	if newState != nil && newState.ID != "" {
		t.Errorf("id = %q, want the ruleset removed from the state", newState.ID)
	}
}

// evaluate is not available for the repository target.
func TestResourceGithubEnterpriseRulesetRejectsEvaluateForRepositoryTarget(t *testing.T) {
	t.Parallel()

	config := baselineRulesetConfig("evaluate", 1)
	config["target"] = "repository"
	delete(config, "rules")
	conditions, _ := config["conditions"].([]any)
	if c, ok := conditions[0].(map[string]any); ok {
		delete(c, "ref_name")
	}
	config["rules"] = []any{map[string]any{"repository_delete": true}}

	_, err := resourceGithubEnterpriseRuleset().SimpleDiff(context.Background(), nil, terraform.NewResourceConfigRaw(config), nil)
	if err == nil || !strings.Contains(err.Error(), `"evaluate" is not available`) {
		t.Errorf("expected the evaluate error, got %v", err)
	}
}

// The shared rule helpers changed with the enterprise ruleset. An organization ruleset like the baseline and
// a required status check of an app must still read back without a diff.
func TestResourceGithubOrganizationRulesetRoundTripAfterSharedHelpers(t *testing.T) {
	t.Parallel()

	for name, config := range map[string]map[string]any{
		"baseline": func() map[string]any {
			c := baselineRulesetConfig("active", 1)
			delete(c, "enterprise_slug")
			c["conditions"] = []any{map[string]any{
				"ref_name":        []any{map[string]any{"include": []any{"~DEFAULT_BRANCH"}, "exclude": []any{}}},
				"repository_name": []any{map[string]any{"include": []any{"~ALL"}, "exclude": []any{}}},
			}}
			return c
		}(),
		"required check": {
			"name":        "platform-ci",
			"target":      "branch",
			"enforcement": "active",
			"bypass_actors": []any{map[string]any{
				"actor_type":  "OrganizationAdmin",
				"bypass_mode": "pull_request",
			}},
			"conditions": []any{map[string]any{
				"ref_name":        []any{map[string]any{"include": []any{"~DEFAULT_BRANCH"}, "exclude": []any{}}},
				"repository_name": []any{map[string]any{"include": []any{"platform"}, "exclude": []any{}}},
			}},
			"rules": []any{map[string]any{
				"required_status_checks": []any{map[string]any{
					"strict_required_status_checks_policy": false,
					"required_check":                       []any{map[string]any{"context": "ci", "integration_id": 56}},
				}},
			}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			stored := map[string]any{}
			mux := http.NewServeMux()
			mux.HandleFunc("/orgs/octo-org/rulesets", func(w http.ResponseWriter, req *http.Request) {
				if err := json.Unmarshal([]byte(mustRead(req.Body)), &stored); err != nil {
					t.Errorf("request body: %s", err)
				}
				stored["id"] = 7
				stored["node_id"] = "RRS_7"
				stored["source_type"] = "Organization"
				stored["source"] = "octo-org"
				w.WriteHeader(http.StatusCreated)
				out, _ := json.Marshal(stored)
				mustWrite(w, string(out))
			})
			mux.HandleFunc("/orgs/octo-org/rulesets/7", func(w http.ResponseWriter, req *http.Request) {
				out, _ := json.Marshal(stored)
				mustWrite(w, string(out))
			})
			mux.HandleFunc("/", func(w http.ResponseWriter, req *http.Request) {
				t.Errorf("unexpected call: %s %s", req.Method, req.URL.Path)
			})
			meta := newEnterpriseRulesetMeta(mux)
			meta.name = "octo-org"

			r := resourceGithubOrganizationRuleset()
			ctx := context.Background()
			cfg := terraform.NewResourceConfigRaw(config)
			diff, err := r.SimpleDiff(ctx, nil, cfg, meta)
			if err != nil {
				t.Fatalf("diff for create: %s", err)
			}
			state, diags := r.Apply(ctx, nil, diff, meta)
			if diags.HasError() {
				t.Fatalf("create: %v", diags)
			}
			state, diags = r.RefreshWithoutUpgrade(ctx, state, meta)
			if diags.HasError() {
				t.Fatalf("refresh: %v", diags)
			}
			diff, err = r.SimpleDiff(ctx, state, cfg, meta)
			if err != nil {
				t.Fatalf("diff after refresh: %s", err)
			}
			if diff != nil && len(diff.Attributes) != 0 {
				t.Errorf("expected no changes after create and refresh, got %v", diff.Attributes)
			}
		})
	}
}

// GitHub leaves out bypass_actors when the caller may not see them, for example the installation token of a
// GitHub App and an enterprise ruleset. The refresh keeps them, so that the plan does not add them again. An
// empty list in the response is a real change.
func TestResourceGithubEnterpriseRulesetKeepsBypassActorsWhenNotReturned(t *testing.T) {
	t.Parallel()

	for mode, wantDiff := range map[string]bool{"omit": false, "empty": true} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()

			fake, mux := newFakeEnterpriseRulesets(t)
			meta := newEnterpriseRulesetMeta(mux)
			r := resourceGithubEnterpriseRuleset()
			ctx := context.Background()

			config := terraform.NewResourceConfigRaw(baselineRulesetConfig("evaluate", 1))
			diff, err := r.SimpleDiff(ctx, nil, config, meta)
			if err != nil {
				t.Fatalf("diff for create: %s", err)
			}
			state, diags := r.Apply(ctx, nil, diff, meta)
			if diags.HasError() {
				t.Fatalf("create: %v", diags)
			}

			fake.mu.Lock()
			fake.bypassActorsOnRead = mode
			fake.mu.Unlock()

			// A new etag in the state is not needed: the fake does not answer 304.
			state, diags = r.RefreshWithoutUpgrade(ctx, state, meta)
			if diags.HasError() {
				t.Fatalf("refresh: %v", diags)
			}
			diff, err = r.SimpleDiff(ctx, state, config, meta)
			if err != nil {
				t.Fatalf("diff after refresh: %s", err)
			}
			gotDiff := diff != nil && len(diff.Attributes) != 0
			if gotDiff != wantDiff {
				t.Errorf("diff after refresh = %v, want a diff: %t", diff, wantDiff)
			}
			if !wantDiff && state.Attributes["bypass_actors.#"] != "1" {
				t.Errorf("bypass_actors.# = %q, want 1", state.Attributes["bypass_actors.#"])
			}
		})
	}
}
