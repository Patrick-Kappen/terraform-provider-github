package github

import (
	"context"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

func dataSourceGithubEnterpriseCustomProperties() *schema.Resource {
	return &schema.Resource{
		Description: "Lists the custom properties of an enterprise: the name, the type and the allowed values of each property.",
		ReadContext: dataSourceGithubEnterpriseCustomPropertiesRead,
		Schema: map[string]*schema.Schema{
			"enterprise_slug": {
				Type:        schema.TypeString,
				Required:    true,
				Description: "The slug of the enterprise.",
			},
			"property_names": {
				Type:        schema.TypeList,
				Computed:    true,
				Elem:        &schema.Schema{Type: schema.TypeString},
				Description: "The names of the properties, sorted without regard to case.",
			},
			"properties": {
				Type:        schema.TypeList,
				Computed:    true,
				Description: "The properties, sorted by name without regard to case.",
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"property_name": {
							Type:        schema.TypeString,
							Computed:    true,
							Description: "The name of the property.",
						},
						"value_type": {
							Type:        schema.TypeString,
							Computed:    true,
							Description: "The type of the value.",
						},
						"required": {
							Type:        schema.TypeBool,
							Computed:    true,
							Description: "Whether each repository must have a value.",
						},
						"default_value": {
							Type:        schema.TypeString,
							Computed:    true,
							Description: "The default value, for the types other than `multi_select`.",
						},
						"default_values": {
							Type:        schema.TypeList,
							Computed:    true,
							Elem:        &schema.Schema{Type: schema.TypeString},
							Description: "The default values, for the type `multi_select`.",
						},
						"description": {
							Type:        schema.TypeString,
							Computed:    true,
							Description: "The description of the property.",
						},
						"allowed_values": {
							Type:        schema.TypeList,
							Computed:    true,
							Elem:        &schema.Schema{Type: schema.TypeString},
							Description: "The allowed values, in order.",
						},
						"values_editable_by": {
							Type:        schema.TypeString,
							Computed:    true,
							Description: "Who can change the values of the property.",
						},
						"regex": {
							Type:        schema.TypeString,
							Computed:    true,
							Description: "The regular expression that each value must match.",
						},
						"require_explicit_values": {
							Type:        schema.TypeBool,
							Computed:    true,
							Description: "Whether a value must be set explicitly on each repository.",
						},
						"source_type": {
							Type:        schema.TypeString,
							Computed:    true,
							Description: "Where the property is defined.",
						},
						"url": {
							Type:        schema.TypeString,
							Computed:    true,
							Description: "The API URL of the property.",
						},
					},
				},
			},
		},
	}
}

func dataSourceGithubEnterpriseCustomPropertiesRead(ctx context.Context, d *schema.ResourceData, m any) diag.Diagnostics {
	meta, _ := m.(*Owner)
	slug, _ := d.Get("enterprise_slug").(string)

	properties, err := listEnterpriseCustomProperties(ctx, meta.v3client, slug)
	if err != nil {
		return diag.Errorf("could not list the custom properties of enterprise %q: %s", slug, err)
	}

	sort.SliceStable(properties, func(i, j int) bool {
		return strings.ToLower(derefString(properties[i].PropertyName)) < strings.ToLower(derefString(properties[j].PropertyName))
	})

	names := make([]any, 0, len(properties))
	items := make([]any, 0, len(properties))
	for _, p := range properties {
		defaultValue, defaultValues := flattenCustomPropertyDefault(p.DefaultValue)
		valuesEditableBy := customPropertyValuesEditableByOrgActors
		if p.ValuesEditableBy != nil && *p.ValuesEditableBy != "" {
			valuesEditableBy = *p.ValuesEditableBy
		}
		names = append(names, derefString(p.PropertyName))
		items = append(items, map[string]any{
			"property_name":           derefString(p.PropertyName),
			"value_type":              p.ValueType,
			"required":                p.Required != nil && *p.Required,
			"default_value":           defaultValue,
			"default_values":          defaultValues,
			"description":             derefString(p.Description),
			"allowed_values":          p.AllowedValues,
			"values_editable_by":      valuesEditableBy,
			"regex":                   derefString(p.Regex),
			"require_explicit_values": p.RequireExplicitValues != nil && *p.RequireExplicitValues,
			"source_type":             derefString(p.SourceType),
			"url":                     derefString(p.URL),
		})
	}

	d.SetId(slug)
	if err := d.Set("property_names", names); err != nil {
		return diag.FromErr(err)
	}
	if err := d.Set("properties", items); err != nil {
		return diag.FromErr(err)
	}
	return nil
}
