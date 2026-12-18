# A property with fixed values. Only organization owners and the platform set the value.

resource "github_enterprise_custom_property" "tier" {
  enterprise_slug    = "my-enterprise"
  property_name      = "tier"
  value_type         = "single_select"
  description        = "Tier of the repository: 0 platform, 1 production, 2 other"
  allowed_values     = ["0", "1", "2"]
  required           = true
  default_value      = "2"
  values_editable_by = "org_actors"
}
