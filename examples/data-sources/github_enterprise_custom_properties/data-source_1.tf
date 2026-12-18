data "github_enterprise_custom_properties" "all" {
  enterprise_slug = "my-enterprise"
}

output "custom_property_names" {
  value = data.github_enterprise_custom_properties.all.property_names
}
