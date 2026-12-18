package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/google/go-github/v92/github"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
)

const (
	customPropertyValuesEditableByOrgActors        = "org_actors"
	customPropertyValuesEditableByOrgAndRepoActors = "org_and_repo_actors"
)

var supportedEnterpriseCustomPropertyValueTypes = []string{
	string(github.PropertyValueTypeString),
	string(github.PropertyValueTypeSingleSelect),
	string(github.PropertyValueTypeMultiSelect),
	string(github.PropertyValueTypeTrueFalse),
	string(github.PropertyValueTypeURL),
}

// enterpriseCustomProperty is the custom property of the enterprise API. go-github v92 has no fields for
// regex and require_explicit_values, and does not escape the name in the path, so the provider sends its own
// requests.
//
// The fields without omitempty are sent as null when they are not set: a PUT replaces the property, and null
// clears a value.
type enterpriseCustomProperty struct {
	PropertyName          *string  `json:"property_name,omitempty"`
	URL                   *string  `json:"url,omitempty"`
	SourceType            *string  `json:"source_type,omitempty"`
	ValueType             string   `json:"value_type"`
	Required              *bool    `json:"required,omitempty"`
	DefaultValue          any      `json:"default_value"`
	Description           *string  `json:"description"`
	AllowedValues         []string `json:"allowed_values"`
	ValuesEditableBy      *string  `json:"values_editable_by"`
	Regex                 *string  `json:"regex"`
	RequireExplicitValues *bool    `json:"require_explicit_values,omitempty"`
}

func enterpriseCustomPropertyPath(enterpriseSlug, propertyName string) string {
	return fmt.Sprintf("enterprises/%s/properties/schema/%s", url.PathEscape(enterpriseSlug), url.PathEscape(propertyName))
}

func getEnterpriseCustomProperty(ctx context.Context, client *github.Client, enterpriseSlug, propertyName string) (*enterpriseCustomProperty, error) {
	req, err := client.NewRequest(ctx, http.MethodGet, enterpriseCustomPropertyPath(enterpriseSlug, propertyName), nil)
	if err != nil {
		return nil, err
	}
	property := new(enterpriseCustomProperty)
	if _, err := client.Do(req, property); err != nil {
		return nil, err
	}
	return property, nil
}

func putEnterpriseCustomProperty(ctx context.Context, client *github.Client, enterpriseSlug, propertyName string, body *enterpriseCustomProperty) (*enterpriseCustomProperty, error) {
	req, err := client.NewRequest(ctx, http.MethodPut, enterpriseCustomPropertyPath(enterpriseSlug, propertyName), body)
	if err != nil {
		return nil, err
	}
	property := new(enterpriseCustomProperty)
	if _, err := client.Do(req, property); err != nil {
		return nil, err
	}
	return property, nil
}

func deleteEnterpriseCustomProperty(ctx context.Context, client *github.Client, enterpriseSlug, propertyName string) (*github.Response, error) {
	req, err := client.NewRequest(ctx, http.MethodDelete, enterpriseCustomPropertyPath(enterpriseSlug, propertyName), nil)
	if err != nil {
		return nil, err
	}
	return client.Do(req, nil)
}

func listEnterpriseCustomProperties(ctx context.Context, client *github.Client, enterpriseSlug string) ([]*enterpriseCustomProperty, error) {
	req, err := client.NewRequest(ctx, http.MethodGet, fmt.Sprintf("enterprises/%s/properties/schema", url.PathEscape(enterpriseSlug)), nil)
	if err != nil {
		return nil, err
	}
	var properties []*enterpriseCustomProperty
	if _, err := client.Do(req, &properties); err != nil {
		return nil, err
	}
	return properties, nil
}

// isGitHubNotFound reports whether err is a 404 response of the GitHub API.
func isGitHubNotFound(err error) bool {
	ghErr, ok := errors.AsType[*github.ErrorResponse](err)
	return ok && ghErr.Response != nil && ghErr.Response.StatusCode == http.StatusNotFound
}

func resourceGithubEnterpriseCustomProperty() *schema.Resource {
	return &schema.Resource{
		Description: "Manages a custom property of an enterprise: the name, the type and the allowed values. " +
			"The values of the property on each repository are not managed by this resource.",

		CreateContext: resourceGithubEnterpriseCustomPropertyCreate,
		ReadContext:   resourceGithubEnterpriseCustomPropertyRead,
		UpdateContext: resourceGithubEnterpriseCustomPropertyUpdate,
		DeleteContext: resourceGithubEnterpriseCustomPropertyDelete,
		Importer: &schema.ResourceImporter{
			StateContext: resourceGithubEnterpriseCustomPropertyImport,
		},

		CustomizeDiff: resourceGithubEnterpriseCustomPropertyDiff,

		Schema: map[string]*schema.Schema{
			"enterprise_slug": {
				Type:             schema.TypeString,
				Required:         true,
				ForceNew:         true,
				ValidateDiagFunc: validation.ToDiagFunc(validation.StringIsNotEmpty),
				Description:      "The slug of the enterprise.",
			},
			"property_name": {
				Type:             schema.TypeString,
				Required:         true,
				ForceNew:         true,
				ValidateDiagFunc: validation.ToDiagFunc(validation.StringLenBetween(1, 75)),
				// GitHub compares property names without regard to case. A difference in case only is not a
				// change: a new name would delete the property and its values on all repositories.
				DiffSuppressFunc: func(_, oldValue, newValue string, _ *schema.ResourceData) bool {
					return strings.EqualFold(oldValue, newValue)
				},
				Description: "The name of the custom property. A change of the name deletes the property, with its values on all repositories, and makes a new property. A difference in case only is not a change.",
			},
			"value_type": {
				Type:             schema.TypeString,
				Required:         true,
				ValidateDiagFunc: validation.ToDiagFunc(validation.StringInSlice(supportedEnterpriseCustomPropertyValueTypes, false)),
				Description:      "The type of the value: `string`, `single_select`, `multi_select`, `true_false` or `url`.",
			},
			"required": {
				Type:        schema.TypeBool,
				Optional:    true,
				Default:     false,
				Description: "Whether each repository must have a value. Default: `false`.",
			},
			"default_value": {
				Type:          schema.TypeString,
				Optional:      true,
				ConflictsWith: []string{"default_values"},
				Description:   "The default value, for the types `string`, `single_select`, `true_false` (`true` or `false`) and `url`.",
			},
			"default_values": {
				Type:          schema.TypeList,
				Optional:      true,
				Elem:          &schema.Schema{Type: schema.TypeString},
				ConflictsWith: []string{"default_value"},
				Description:   "The default values, for the type `multi_select`.",
			},
			"description": {
				Type:        schema.TypeString,
				Optional:    true,
				Description: "A short description of the property.",
			},
			"allowed_values": {
				Type:        schema.TypeList,
				Optional:    true,
				MaxItems:    200,
				Elem:        &schema.Schema{Type: schema.TypeString},
				Description: "The allowed values, in order. Required for the types `single_select` and `multi_select`, not allowed for the other types. At most 200 values.",
			},
			"values_editable_by": {
				Type:             schema.TypeString,
				Optional:         true,
				Default:          customPropertyValuesEditableByOrgActors,
				ValidateDiagFunc: validation.ToDiagFunc(validation.StringInSlice([]string{customPropertyValuesEditableByOrgActors, customPropertyValuesEditableByOrgAndRepoActors}, false)),
				Description:      "Who can change the values of the property: `org_actors` (organization owners and actors with the permission for custom properties) or `org_and_repo_actors` (also repository administrators). Default: `org_actors`.",
			},
			"regex": {
				Type:             schema.TypeString,
				Optional:         true,
				ValidateDiagFunc: validation.ToDiagFunc(validation.StringIsValidRegExp),
				Description:      "A regular expression (RE2) that each value must match. Only for the type `string`.",
			},
			"require_explicit_values": {
				Type:        schema.TypeBool,
				Optional:    true,
				Default:     false,
				Description: "Whether a value must be set explicitly on each repository. Default: `false`.",
			},
			"source_type": {
				Type:        schema.TypeString,
				Computed:    true,
				Description: "Where the property is defined: `enterprise`.",
			},
			"url": {
				Type:        schema.TypeString,
				Computed:    true,
				Description: "The API URL of the property.",
			},
		},
	}
}

func resourceGithubEnterpriseCustomPropertyBody(d *schema.ResourceData) *enterpriseCustomProperty {
	valueType, _ := d.Get("value_type").(string)
	required, _ := d.Get("required").(bool)
	requireExplicitValues, _ := d.Get("require_explicit_values").(bool)
	valuesEditableBy, _ := d.Get("values_editable_by").(string)

	body := &enterpriseCustomProperty{
		ValueType:             valueType,
		Required:              &required,
		RequireExplicitValues: &requireExplicitValues,
		ValuesEditableBy:      &valuesEditableBy,
		AllowedValues:         customPropertyStrings(d.Get("allowed_values")),
	}

	if v, _ := d.Get("description").(string); v != "" {
		body.Description = &v
	}
	if v, _ := d.Get("regex").(string); v != "" {
		body.Regex = &v
	}
	if valueType == string(github.PropertyValueTypeMultiSelect) {
		if values := customPropertyStrings(d.Get("default_values")); len(values) > 0 {
			body.DefaultValue = values
		}
	} else if v, _ := d.Get("default_value").(string); v != "" {
		body.DefaultValue = v
	}

	return body
}

// customPropertyStrings returns the strings of a list attribute, or nil for an empty list.
func customPropertyStrings(v any) []string {
	items, _ := v.([]any)
	if len(items) == 0 {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		s, _ := item.(string)
		out = append(out, s)
	}
	return out
}

func resourceGithubEnterpriseCustomPropertyCreate(ctx context.Context, d *schema.ResourceData, m any) diag.Diagnostics {
	meta, _ := m.(*Owner)
	client := meta.v3client
	enterpriseSlug, _ := d.Get("enterprise_slug").(string)
	propertyName, _ := d.Get("property_name").(string)

	// The PUT creates or replaces. A property that exists already must be imported, so that the apply does not
	// replace a property that it did not make.
	_, err := getEnterpriseCustomProperty(ctx, client, enterpriseSlug, propertyName)
	switch {
	case err == nil:
		return diag.Errorf("the custom property %q exists already in enterprise %q: import it with the ID %q", propertyName, enterpriseSlug, enterpriseSlug+idSeparator+propertyName)
	case !isGitHubNotFound(err):
		return diag.Errorf("could not check custom property %q of enterprise %q: %s", propertyName, enterpriseSlug, err)
	}

	tflog.Debug(ctx, "Creating enterprise custom property", map[string]any{
		"enterprise_slug": enterpriseSlug,
		"property_name":   propertyName,
	})

	property, err := putEnterpriseCustomProperty(ctx, client, enterpriseSlug, propertyName, resourceGithubEnterpriseCustomPropertyBody(d))
	if err != nil {
		return diag.Errorf("could not create custom property %q of enterprise %q: %s", propertyName, enterpriseSlug, err)
	}

	name := propertyName
	if property.PropertyName != nil && *property.PropertyName != "" {
		name = *property.PropertyName
	}
	id, err := buildID(escapeIDPart(enterpriseSlug), name)
	if err != nil {
		return diag.FromErr(err)
	}
	d.SetId(id)

	return resourceGithubEnterpriseCustomPropertyRead(ctx, d, m)
}

func resourceGithubEnterpriseCustomPropertyRead(ctx context.Context, d *schema.ResourceData, m any) diag.Diagnostics {
	meta, _ := m.(*Owner)
	enterpriseSlug, _ := d.Get("enterprise_slug").(string)
	propertyName, _ := d.Get("property_name").(string)

	property, err := getEnterpriseCustomProperty(ctx, meta.v3client, enterpriseSlug, propertyName)
	if err != nil {
		if isGitHubNotFound(err) {
			tflog.Info(ctx, "Removing enterprise custom property from state because it no longer exists in GitHub", map[string]any{
				"enterprise_slug": enterpriseSlug,
				"property_name":   propertyName,
			})
			d.SetId("")
			return nil
		}
		return diag.Errorf("could not read custom property %q of enterprise %q: %s", propertyName, enterpriseSlug, err)
	}

	if err := setEnterpriseCustomPropertyState(d, property); err != nil {
		return diag.FromErr(err)
	}
	return nil
}

func setEnterpriseCustomPropertyState(d *schema.ResourceData, property *enterpriseCustomProperty) error {
	defaultValue, defaultValues := flattenCustomPropertyDefault(property.DefaultValue)

	// A null in the response is the default of the API.
	valuesEditableBy := customPropertyValuesEditableByOrgActors
	if property.ValuesEditableBy != nil && *property.ValuesEditableBy != "" {
		valuesEditableBy = *property.ValuesEditableBy
	}

	values := map[string]any{
		"value_type":              property.ValueType,
		"required":                property.Required != nil && *property.Required,
		"default_value":           defaultValue,
		"default_values":          defaultValues,
		"description":             derefString(property.Description),
		"allowed_values":          property.AllowedValues,
		"values_editable_by":      valuesEditableBy,
		"regex":                   derefString(property.Regex),
		"require_explicit_values": property.RequireExplicitValues != nil && *property.RequireExplicitValues,
		"source_type":             derefString(property.SourceType),
		"url":                     derefString(property.URL),
	}
	if property.PropertyName != nil && *property.PropertyName != "" {
		values["property_name"] = *property.PropertyName
	}
	for k, v := range values {
		if err := d.Set(k, v); err != nil {
			return fmt.Errorf("could not set %s: %w", k, err)
		}
	}
	return nil
}

// flattenCustomPropertyDefault returns the default of a property: a string for the single value types, or a
// list for multi_select. The API returns a string, an array, or null.
func flattenCustomPropertyDefault(v any) (string, []string) {
	switch value := v.(type) {
	case string:
		return value, nil
	case bool:
		if value {
			return "true", nil
		}
		return "false", nil
	case []any:
		out := make([]string, 0, len(value))
		for _, item := range value {
			out = append(out, fmt.Sprint(item))
		}
		return "", out
	case []string:
		return "", value
	default:
		return "", nil
	}
}

func derefString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func resourceGithubEnterpriseCustomPropertyUpdate(ctx context.Context, d *schema.ResourceData, m any) diag.Diagnostics {
	meta, _ := m.(*Owner)
	enterpriseSlug, _ := d.Get("enterprise_slug").(string)
	propertyName, _ := d.Get("property_name").(string)

	tflog.Debug(ctx, "Updating enterprise custom property", map[string]any{
		"enterprise_slug": enterpriseSlug,
		"property_name":   propertyName,
	})

	if _, err := putEnterpriseCustomProperty(ctx, meta.v3client, enterpriseSlug, propertyName, resourceGithubEnterpriseCustomPropertyBody(d)); err != nil {
		return diag.Errorf("could not update custom property %q of enterprise %q: %s", propertyName, enterpriseSlug, err)
	}

	return resourceGithubEnterpriseCustomPropertyRead(ctx, d, m)
}

func resourceGithubEnterpriseCustomPropertyDelete(ctx context.Context, d *schema.ResourceData, m any) diag.Diagnostics {
	meta, _ := m.(*Owner)
	enterpriseSlug, _ := d.Get("enterprise_slug").(string)
	propertyName, _ := d.Get("property_name").(string)

	tflog.Debug(ctx, "Deleting enterprise custom property", map[string]any{
		"enterprise_slug": enterpriseSlug,
		"property_name":   propertyName,
	})

	if _, err := deleteEnterpriseCustomProperty(ctx, meta.v3client, enterpriseSlug, propertyName); err != nil {
		if isGitHubNotFound(err) {
			return nil
		}
		return diag.Errorf("could not delete custom property %q of enterprise %q: %s", propertyName, enterpriseSlug, err)
	}
	return nil
}

func resourceGithubEnterpriseCustomPropertyImport(_ context.Context, d *schema.ResourceData, _ any) ([]*schema.ResourceData, error) {
	enterpriseSlug, propertyName, err := parseID2(d.Id())
	if err != nil || enterpriseSlug == "" || propertyName == "" {
		return nil, fmt.Errorf("invalid enterprise custom property ID %q (expected format: <enterprise_slug>:<property_name>)", d.Id())
	}
	if err := d.Set("enterprise_slug", unescapeIDPart(enterpriseSlug)); err != nil {
		return nil, err
	}
	if err := d.Set("property_name", propertyName); err != nil {
		return nil, err
	}
	return []*schema.ResourceData{d}, nil
}

// resourceGithubEnterpriseCustomPropertyDiff checks the combinations of the type and the other arguments at plan
// time: first the arguments that the type does not allow, then the values. Unknown values are not checked.
func resourceGithubEnterpriseCustomPropertyDiff(_ context.Context, d *schema.ResourceDiff, _ any) error {
	valueType, _ := d.Get("value_type").(string)
	if valueType == "" || !d.NewValueKnown("value_type") {
		return nil
	}
	isSelect := valueType == string(github.PropertyValueTypeSingleSelect) || valueType == string(github.PropertyValueTypeMultiSelect)
	isMultiSelect := valueType == string(github.PropertyValueTypeMultiSelect)

	defaultValue, _ := d.Get("default_value").(string)
	defaultValueKnown := d.NewValueKnown("default_value")
	defaultValues := customPropertyStrings(d.Get("default_values"))
	defaultValuesKnown := d.NewValueKnown("default_values")
	allowed := customPropertyStrings(d.Get("allowed_values"))
	allowedKnown := d.NewValueKnown("allowed_values")

	// The arguments that the type does not allow.
	switch {
	case defaultValueKnown && defaultValue != "" && isMultiSelect:
		return errors.New("use default_values, not default_value, for the type \"multi_select\"")
	case defaultValuesKnown && len(defaultValues) > 0 && !isMultiSelect:
		return fmt.Errorf("default_values is only for the type \"multi_select\", not %q", valueType)
	case allowedKnown && !isSelect && len(allowed) > 0:
		return fmt.Errorf("allowed_values is not allowed for the type %q", valueType)
	case allowedKnown && isSelect && len(allowed) == 0:
		return fmt.Errorf("allowed_values is required for the type %q", valueType)
	}
	if regex, _ := d.Get("regex").(string); d.NewValueKnown("regex") && regex != "" && valueType != string(github.PropertyValueTypeString) {
		return fmt.Errorf("regex is only for the type \"string\", not %q", valueType)
	}

	// The values.
	if defaultValueKnown && defaultValue != "" {
		switch valueType {
		case string(github.PropertyValueTypeTrueFalse):
			if defaultValue != "true" && defaultValue != "false" {
				return fmt.Errorf("default_value must be \"true\" or \"false\" for the type \"true_false\", not %q", defaultValue)
			}
		case string(github.PropertyValueTypeSingleSelect):
			if allowedKnown && !slices.Contains(allowed, defaultValue) {
				return fmt.Errorf("default_value %q is not in allowed_values", defaultValue)
			}
		}
	}
	if defaultValuesKnown && allowedKnown && isMultiSelect {
		for _, v := range defaultValues {
			if !slices.Contains(allowed, v) {
				return fmt.Errorf("default_values: %q is not in allowed_values", v)
			}
		}
	}

	return nil
}
