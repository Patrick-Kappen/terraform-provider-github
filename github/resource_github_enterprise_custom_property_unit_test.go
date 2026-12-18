package github

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-github/v92/github"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
)

const fakeEnterpriseCustomPropertiesPath = "/enterprises/octo-enterprise/properties/schema"

// fakeEnterpriseCustomProperties is an in-memory version of the custom property API of an enterprise. Names
// are compared without regard to case, as GitHub does. A PUT stores the request body and adds the fields that
// GitHub adds.
type fakeEnterpriseCustomProperties struct {
	mu         sync.Mutex
	properties map[string]map[string]any
	calls      []string
	rawPaths   []string
	// nullsOnRead returns null for the optional fields that are empty, as GitHub does for a property that was
	// made without them.
	nullsOnRead bool
}

func newFakeEnterpriseCustomProperties(t *testing.T) (*fakeEnterpriseCustomProperties, *http.ServeMux) {
	t.Helper()

	f := &fakeEnterpriseCustomProperties{properties: map[string]map[string]any{}}
	mux := http.NewServeMux()
	mux.HandleFunc(fakeEnterpriseCustomPropertiesPath, func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet {
			t.Errorf("unexpected method %s", req.Method)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.calls = append(f.calls, "list")
		list := make([]map[string]any, 0, len(f.properties))
		for _, p := range f.properties {
			list = append(list, f.response(p))
		}
		out, _ := json.Marshal(list)
		mustWrite(w, string(out))
	})
	mux.HandleFunc(fakeEnterpriseCustomPropertiesPath+"/", func(w http.ResponseWriter, req *http.Request) {
		name := strings.TrimPrefix(req.URL.Path, fakeEnterpriseCustomPropertiesPath+"/")
		key := strings.ToLower(name)
		f.mu.Lock()
		defer f.mu.Unlock()
		f.rawPaths = append(f.rawPaths, req.URL.EscapedPath())
		existing, ok := f.properties[key]
		switch req.Method {
		case http.MethodGet:
			f.calls = append(f.calls, "get")
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				mustWrite(w, `{"message":"Not Found"}`)
				return
			}
			out, _ := json.Marshal(f.response(existing))
			mustWrite(w, string(out))
		case http.MethodPut:
			f.calls = append(f.calls, "put")
			var body map[string]any
			if err := json.Unmarshal([]byte(mustRead(req.Body)), &body); err != nil {
				t.Errorf("request body is not JSON: %s", err)
				return
			}
			if _, sent := body["property_name"]; sent {
				t.Errorf("the PUT body must not contain property_name: %v", body)
			}
			// GitHub keeps the case of the name of an existing property.
			body["property_name"] = name
			if ok {
				body["property_name"] = existing["property_name"]
			}
			body["source_type"] = "enterprise"
			body["url"] = "https://api.github.com" + fakeEnterpriseCustomPropertiesPath + "/" + name
			f.properties[key] = body
			out, _ := json.Marshal(f.response(body))
			mustWrite(w, string(out))
		case http.MethodDelete:
			f.calls = append(f.calls, "delete")
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				mustWrite(w, `{"message":"Not Found"}`)
				return
			}
			delete(f.properties, key)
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

func (f *fakeEnterpriseCustomProperties) response(p map[string]any) map[string]any {
	out := maps.Clone(p)
	if f.nullsOnRead {
		for _, k := range []string{"description", "allowed_values", "values_editable_by", "regex", "default_value"} {
			if v, ok := out[k]; !ok || v == "" {
				out[k] = nil
			}
		}
	}
	return out
}

func newEnterpriseCustomPropertyMeta(mux *http.ServeMux) *Owner {
	v3, _ := github.NewClient(github.WithHTTPClient(&http.Client{Transport: localRoundTripper{handler: mux}}))
	return &Owner{v3client: v3, maxPerPage: 100}
}

// tierPropertyConfig is the property "tier" of the platform: one of 0, 1 and 2, set by the platform only.
func tierPropertyConfig() map[string]any {
	return map[string]any{
		"enterprise_slug":    "octo-enterprise",
		"property_name":      "tier",
		"value_type":         "single_select",
		"required":           true,
		"default_value":      "2",
		"description":        "Tier of the repository",
		"allowed_values":     []any{"0", "1", "2"},
		"values_editable_by": "org_actors",
	}
}

func applyEnterpriseCustomProperty(t *testing.T, meta *Owner, state *terraform.InstanceState, config map[string]any) *terraform.InstanceState {
	t.Helper()
	r := resourceGithubEnterpriseCustomProperty()
	diff, err := r.SimpleDiff(context.Background(), state, terraform.NewResourceConfigRaw(config), meta)
	if err != nil {
		t.Fatalf("diff: %s", err)
	}
	newState, diags := r.Apply(context.Background(), state, diff, meta)
	if diags.HasError() {
		t.Fatalf("apply: %v", diags)
	}
	return newState
}

func assertNoEnterpriseCustomPropertyDiff(t *testing.T, meta *Owner, state *terraform.InstanceState, config map[string]any) *terraform.InstanceState {
	t.Helper()
	r := resourceGithubEnterpriseCustomProperty()
	state, diags := r.RefreshWithoutUpgrade(context.Background(), state, meta)
	if diags.HasError() {
		t.Fatalf("refresh: %v", diags)
	}
	diff, err := r.SimpleDiff(context.Background(), state, terraform.NewResourceConfigRaw(config), meta)
	if err != nil {
		t.Fatalf("diff after refresh: %s", err)
	}
	if diff != nil && len(diff.Attributes) != 0 {
		t.Fatalf("expected no changes after refresh, got %v", diff.Attributes)
	}
	return state
}

// The property can be created, read back without a diff, updated in place, and deleted.
func TestResourceGithubEnterpriseCustomPropertyLifecycle(t *testing.T) {
	t.Parallel()

	fake, mux := newFakeEnterpriseCustomProperties(t)
	meta := newEnterpriseCustomPropertyMeta(mux)

	config := tierPropertyConfig()
	state := applyEnterpriseCustomProperty(t, meta, nil, config)
	if got, want := state.ID, "octo-enterprise:tier"; got != want {
		t.Errorf("id = %q, want %q", got, want)
	}
	if got := state.Attributes["source_type"]; got != "enterprise" {
		t.Errorf("source_type = %q, want enterprise", got)
	}

	sent := fake.properties["tier"]
	sentJSON, _ := json.Marshal(sent)
	for _, want := range []string{`"value_type":"single_select"`, `"allowed_values":["0","1","2"]`, `"default_value":"2"`, `"required":true`, `"values_editable_by":"org_actors"`, `"regex":null`, `"require_explicit_values":false`, `"description":"Tier of the repository"`} {
		if !strings.Contains(string(sentJSON), want) {
			t.Errorf("body = %s, want %s", sentJSON, want)
		}
	}

	state = assertNoEnterpriseCustomPropertyDiff(t, meta, state, config)

	// Update: a new value and a new description are changed in place.
	config["allowed_values"] = []any{"0", "1", "2", "3"}
	config["description"] = "Tier"
	r := resourceGithubEnterpriseCustomProperty()
	diff, err := r.SimpleDiff(context.Background(), state, terraform.NewResourceConfigRaw(config), meta)
	if err != nil {
		t.Fatalf("diff for update: %s", err)
	}
	if diff == nil || diff.RequiresNew() {
		t.Fatalf("expected an update in place, got %v", diff)
	}
	state = applyEnterpriseCustomProperty(t, meta, state, config)
	if got, _ := json.Marshal(fake.properties["tier"]["allowed_values"]); string(got) != `["0","1","2","3"]` {
		t.Errorf("allowed_values after update = %s", got)
	}
	state = assertNoEnterpriseCustomPropertyDiff(t, meta, state, config)

	// Delete.
	if _, diags := r.Apply(context.Background(), state, &terraform.InstanceDiff{Destroy: true}, meta); diags.HasError() {
		t.Fatalf("delete: %v", diags)
	}
	if _, ok := fake.properties["tier"]; ok {
		t.Errorf("the property still exists after delete")
	}
	if got := strings.Join(fake.calls, ","); !strings.HasPrefix(got, "get,put,get") || !strings.HasSuffix(got, "delete") {
		t.Errorf("calls = %s, want get,put,get first and delete last", got)
	}
}

// A create does not take over a property that exists: the PUT would replace it.
func TestResourceGithubEnterpriseCustomPropertyCreateRefusesExistingProperty(t *testing.T) {
	t.Parallel()

	fake, mux := newFakeEnterpriseCustomProperties(t)
	fake.properties["tier"] = map[string]any{"property_name": "Tier", "value_type": "string"}
	meta := newEnterpriseCustomPropertyMeta(mux)

	r := resourceGithubEnterpriseCustomProperty()
	diff, err := r.SimpleDiff(context.Background(), nil, terraform.NewResourceConfigRaw(tierPropertyConfig()), meta)
	if err != nil {
		t.Fatalf("diff: %s", err)
	}
	_, diags := r.Apply(context.Background(), nil, diff, meta)
	if !diags.HasError() || !strings.Contains(diags[0].Summary, "exists already") || !strings.Contains(diags[0].Summary, `"octo-enterprise:tier"`) {
		t.Fatalf("expected the error for an existing property, got %v", diags)
	}
	if slices.Contains(fake.calls, "put") {
		t.Errorf("the create sent a PUT for an existing property: %v", fake.calls)
	}
	if got := fake.properties["tier"]["value_type"]; got != "string" {
		t.Errorf("the existing property changed: value_type = %v", got)
	}
}

// A property that was deleted outside Terraform is removed from the state on refresh.
func TestResourceGithubEnterpriseCustomPropertyReadRemovesMissingProperty(t *testing.T) {
	t.Parallel()

	_, mux := newFakeEnterpriseCustomProperties(t)
	meta := newEnterpriseCustomPropertyMeta(mux)

	state := &terraform.InstanceState{ID: "octo-enterprise:tier", Attributes: map[string]string{
		"id":              "octo-enterprise:tier",
		"enterprise_slug": "octo-enterprise",
		"property_name":   "tier",
		"value_type":      "string",
	}}
	newState, diags := resourceGithubEnterpriseCustomProperty().RefreshWithoutUpgrade(context.Background(), state, meta)
	if diags.HasError() {
		t.Fatalf("refresh: %v", diags)
	}
	if newState != nil && newState.ID != "" {
		t.Errorf("id = %q, want the property removed from the state", newState.ID)
	}
}

// GitHub keeps the case of the name of the property. A difference in case only must not delete the property
// and its values.
func TestResourceGithubEnterpriseCustomPropertyCaseOnlyNameIsNotAChange(t *testing.T) {
	t.Parallel()

	fake, mux := newFakeEnterpriseCustomProperties(t)
	meta := newEnterpriseCustomPropertyMeta(mux)

	config := tierPropertyConfig()
	config["property_name"] = "Tier"
	state := applyEnterpriseCustomProperty(t, meta, nil, config)
	if got := fake.properties["tier"]["property_name"]; got != "Tier" {
		t.Fatalf("property_name in GitHub = %v, want Tier", got)
	}

	config["property_name"] = "tier"
	r := resourceGithubEnterpriseCustomProperty()
	diff, err := r.SimpleDiff(context.Background(), state, terraform.NewResourceConfigRaw(config), meta)
	if err != nil {
		t.Fatalf("diff: %s", err)
	}
	if diff != nil && (diff.RequiresNew() || len(diff.Attributes) != 0) {
		t.Fatalf("expected no change for a difference in case, got %v", diff.Attributes)
	}
}

// multi_select sends and reads its default as a list.
func TestResourceGithubEnterpriseCustomPropertyMultiSelectDefaults(t *testing.T) {
	t.Parallel()

	fake, mux := newFakeEnterpriseCustomProperties(t)
	meta := newEnterpriseCustomPropertyMeta(mux)

	config := map[string]any{
		"enterprise_slug": "octo-enterprise",
		"property_name":   "languages",
		"value_type":      "multi_select",
		"allowed_values":  []any{"go", "hcl", "python"},
		"default_values":  []any{"hcl", "go"},
	}
	state := applyEnterpriseCustomProperty(t, meta, nil, config)
	if got, _ := json.Marshal(fake.properties["languages"]["default_value"]); string(got) != `["hcl","go"]` {
		t.Errorf("default_value sent = %s, want a list", got)
	}
	assertNoEnterpriseCustomPropertyDiff(t, meta, state, config)
}

// GitHub returns null for the optional fields that are not set. A minimal configuration reads back without a
// diff.
func TestResourceGithubEnterpriseCustomPropertyNullsFromTheAPI(t *testing.T) {
	t.Parallel()

	fake, mux := newFakeEnterpriseCustomProperties(t)
	fake.nullsOnRead = true
	meta := newEnterpriseCustomPropertyMeta(mux)

	config := map[string]any{
		"enterprise_slug": "octo-enterprise",
		"property_name":   "team",
		"value_type":      "string",
		"regex":           "^[a-z0-9-]+$",
	}
	state := applyEnterpriseCustomProperty(t, meta, nil, config)
	sentJSON, _ := json.Marshal(fake.properties["team"])
	for _, want := range []string{`"allowed_values":null`, `"default_value":null`, `"description":null`, `"regex":"^[a-z0-9-]+$"`} {
		if !strings.Contains(string(sentJSON), want) {
			t.Errorf("body = %s, want %s", sentJSON, want)
		}
	}

	fake.properties["team"]["values_editable_by"] = nil
	assertNoEnterpriseCustomPropertyDiff(t, meta, state, config)
}

// A name with characters that have a meaning in a URL is escaped in the path.
func TestResourceGithubEnterpriseCustomPropertyEscapesTheName(t *testing.T) {
	t.Parallel()

	fake, mux := newFakeEnterpriseCustomProperties(t)
	meta := newEnterpriseCustomPropertyMeta(mux)

	config := map[string]any{
		"enterprise_slug": "octo-enterprise",
		"property_name":   "cost#center",
		"value_type":      "string",
	}
	state := applyEnterpriseCustomProperty(t, meta, nil, config)
	if _, ok := fake.properties["cost#center"]; !ok {
		t.Fatalf("the property was not stored under its name: %v", fake.properties)
	}
	for _, p := range fake.rawPaths {
		if !strings.HasSuffix(p, "/cost%23center") {
			t.Errorf("path = %s, want the name escaped", p)
		}
	}
	if got, want := state.ID, "octo-enterprise:cost#center"; got != want {
		t.Errorf("id = %q, want %q", got, want)
	}
}

// The combinations of the type and the other arguments are checked at plan time.
func TestResourceGithubEnterpriseCustomPropertyValidation(t *testing.T) {
	t.Parallel()

	base := func(valueType string, extra map[string]any) map[string]any {
		c := map[string]any{"enterprise_slug": "octo-enterprise", "property_name": "p", "value_type": valueType}
		maps.Copy(c, extra)
		return c
	}

	for name, tc := range map[string]struct {
		config  map[string]any
		wantErr string
	}{
		"select without allowed values":    {base("single_select", nil), "allowed_values is required"},
		"string with allowed values":       {base("string", map[string]any{"allowed_values": []any{"a"}}), "allowed_values is not allowed"},
		"default not allowed":              {base("single_select", map[string]any{"allowed_values": []any{"0", "1"}, "default_value": "2"}), `default_value "2" is not in allowed_values`},
		"default values not allowed":       {base("multi_select", map[string]any{"allowed_values": []any{"a"}, "default_values": []any{"b"}}), `"b" is not in allowed_values`},
		"single default for multi select":  {base("multi_select", map[string]any{"allowed_values": []any{"a"}, "default_value": "a"}), "use default_values"},
		"default values for string":        {base("string", map[string]any{"default_values": []any{"a"}}), "default_values is only for"},
		"regex for single select":          {base("single_select", map[string]any{"allowed_values": []any{"a"}, "regex": "^a$"}), "regex is only for"},
		"true_false with another default":  {base("true_false", map[string]any{"default_value": "yes"}), `must be "true" or "false"`},
		"invalid regex":                    {base("string", map[string]any{"regex": "("}), "regex"},
		"default value and default values": {base("multi_select", map[string]any{"allowed_values": []any{"a"}, "default_value": "a", "default_values": []any{"a"}}), "conflicts with"},
		"string with regex":                {base("string", map[string]any{"regex": "^[a-z]+$", "default_value": "abc"}), ""},
		"true_false":                       {base("true_false", map[string]any{"default_value": "false", "required": true}), ""},
		"single select":                    {tierPropertyConfig(), ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := resourceGithubEnterpriseCustomProperty()
			cfg := terraform.NewResourceConfigRaw(tc.config)
			var errs []string
			for _, d := range r.Validate(cfg) {
				errs = append(errs, d.Summary+" "+d.Detail)
			}
			if len(errs) == 0 {
				if _, err := r.SimpleDiff(context.Background(), nil, cfg, nil); err != nil {
					errs = append(errs, err.Error())
				}
			}
			got := strings.Join(errs, "; ")
			switch {
			case tc.wantErr == "" && got != "":
				t.Errorf("unexpected error: %s", got)
			case tc.wantErr != "" && !strings.Contains(got, tc.wantErr):
				t.Errorf("error = %q, want %q", got, tc.wantErr)
			}
		})
	}
}

// The import ID is <enterprise_slug>:<property_name>.
func TestResourceGithubEnterpriseCustomPropertyImport(t *testing.T) {
	t.Parallel()

	r := resourceGithubEnterpriseCustomProperty()
	for id, want := range map[string][2]string{
		"octo-enterprise:tier":  {"octo-enterprise", "tier"},
		"octo-enterprise:a:b":   {"octo-enterprise", "a:b"},
		"octo??enterprise:tier": {"octo:enterprise", "tier"},
		"tier":                  {},
		"octo-enterprise:":      {},
		":tier":                 {},
	} {
		d := schema.TestResourceDataRaw(t, r.Schema, map[string]any{})
		d.SetId(id)
		_, err := resourceGithubEnterpriseCustomPropertyImport(context.Background(), d, nil)
		if want == ([2]string{}) {
			if err == nil {
				t.Errorf("import %q: expected an error", id)
			}
			continue
		}
		if err != nil {
			t.Errorf("import %q: %s", id, err)
			continue
		}
		slug, _ := d.Get("enterprise_slug").(string)
		name, _ := d.Get("property_name").(string)
		if got := [2]string{slug, name}; got != want {
			t.Errorf("import %q = %v, want %v", id, got, want)
		}
	}
}

// The data source lists all properties of the enterprise, sorted by name without regard to case.
func TestDataSourceGithubEnterpriseCustomProperties(t *testing.T) {
	t.Parallel()

	fake, mux := newFakeEnterpriseCustomProperties(t)
	fake.properties["zeta"] = map[string]any{"property_name": "zeta", "value_type": "string", "source_type": "enterprise"}
	fake.properties["alpha"] = map[string]any{"property_name": "Alpha", "value_type": "multi_select", "allowed_values": []any{"a", "b"}, "default_value": []any{"b"}, "values_editable_by": "org_and_repo_actors", "required": true}
	meta := newEnterpriseCustomPropertyMeta(mux)

	d := schema.TestResourceDataRaw(t, dataSourceGithubEnterpriseCustomProperties().Schema, map[string]any{"enterprise_slug": "octo-enterprise"})
	if diags := dataSourceGithubEnterpriseCustomPropertiesRead(context.Background(), d, meta); diags.HasError() {
		t.Fatalf("read: %v", diags)
	}
	if got, _ := json.Marshal(d.Get("property_names")); string(got) != `["Alpha","zeta"]` {
		t.Errorf("property_names = %s", got)
	}
	if got := d.Get("properties.0.default_values.0"); got != "b" {
		t.Errorf("default_values of Alpha = %v, want b", got)
	}
	if got := d.Get("properties.0.values_editable_by"); got != "org_and_repo_actors" {
		t.Errorf("values_editable_by of Alpha = %v", got)
	}
	if got := d.Get("properties.1.values_editable_by"); got != "org_actors" {
		t.Errorf("values_editable_by of zeta = %v, want the default org_actors", got)
	}
	if got := d.Get("properties.0.required"); got != true {
		t.Errorf("required of Alpha = %v", got)
	}
}
