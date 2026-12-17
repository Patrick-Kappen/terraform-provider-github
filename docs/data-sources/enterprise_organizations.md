---
page_title: "github_enterprise_organizations (Data Source) - GitHub"
description: |-
  Lists the organizations of an enterprise.
---

# github_enterprise_organizations (Data Source)

Use this data source to list the organizations of a GitHub enterprise. It works with a personal access token of
an enterprise owner, and with the installation of a GitHub App on the enterprise (the default `legacy_client = true`).

A use case: compare the organizations of the enterprise with the organizations in your configuration, and fail
the plan when an organization exists that is not managed.

## Example Usage

```hcl
data "github_enterprise_organizations" "all" {
  enterprise_slug = "example-co"
}

locals {
  managed   = ["example-platform", "example-sandbox"]
  unmanaged = setsubtract([for l in data.github_enterprise_organizations.all.logins : lower(l)], local.managed)
}

resource "terraform_data" "organizations_check" {
  lifecycle {
    precondition {
      condition     = length(local.unmanaged) == 0
      error_message = "Organizations that are not in the code: ${join(", ", local.unmanaged)}."
    }
  }
}
```

## Argument Reference

- `enterprise_slug` - (Required) The slug of the enterprise.

## Attributes Reference

- `id` - The slug of the enterprise.
- `logins` - The logins of the organizations, sorted without regard to case.
- `organizations` - The organizations of the enterprise, sorted by login without regard to case. Each has:
  - `id` - The node ID of the organization.
  - `database_id` - The database ID of the organization.
  - `login` - The login of the organization.
  - `name` - The display name of the organization. Empty when it is not set.
