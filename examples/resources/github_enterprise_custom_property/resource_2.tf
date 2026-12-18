# A free text property. Each value must match the regular expression.

resource "github_enterprise_custom_property" "team" {
  enterprise_slug         = "my-enterprise"
  property_name           = "team"
  value_type              = "string"
  description             = "The team that owns the repository"
  regex                   = "^[a-z0-9]+(-[a-z0-9]+)*$"
  require_explicit_values = true
}
