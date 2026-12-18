---
page_title: "github_enterprise_organization (Resource) - GitHub"
description: |-
  Create and manages a GitHub enterprise organization.
---

# github_enterprise_organization (Resource)

This resource allows you to create and manage a GitHub enterprise organization.

## Authentication

This resource works with a personal access token of an enterprise owner, or with a GitHub App that is
installed on the enterprise. With a GitHub App, the organization is created through the enterprise
installation, the app is then installed on the new organization, and that installation is used for all
organization-level operations. The app needs these permissions:

- Enterprise: "Enterprise organizations" (write) and "Enterprise organization installations" (write)
- Organization: "Administration" (write) and "Members" (write)

Configure the provider with the installation of the app on the enterprise:

```hcl
provider "github" {
  # The provider looks up the owner when it starts, so this must be an existing user or organization,
  # not the enterprise slug.
  owner = "some-existing-org"

  app_auth {
    id              = var.app_id
    installation_id = var.enterprise_installation_id # the installation on the enterprise
    pem_file        = var.app_private_key
  }
}
```

This requires the default `legacy_client = true`; the new client implementation does not support
enterprise installations yet.

The app is installed on a new organization with access to all repositories. GitHub only allows an installation
without repository access when the app requests no repository permissions.

With a GitHub App, owners in `admin_logins` are added through the installation on the organization. In an
enterprise with managed users they become owners immediately; otherwise they receive an invitation and are
only listed as owners after they accept it.

A login that is removed from `admin_logins` loses the owner role and stays a member of the organization.
This resource never removes a member from the organization; membership comes from teams and, with
Enterprise Managed Users, from the identity provider.

Organizations that already exist must have the app installed before they can be imported or managed. The
app is never installed implicitly on an organization that this resource did not create: reading such an
organization shows a warning, and updating or deleting it fails until the app is installed on it. A suspended
installation is treated the same way; this resource never unsuspends it.

If the app cannot be installed on a newly created organization, the apply shows a warning, the organization
is kept in state with `app_setup_pending = true`, and the next `terraform apply` installs the app and applies
the remaining settings. Destroying such an organization installs the app first, because the app can only
delete the organization through that installation.

### Other GitHub Apps on a new organization

`additional_app_slugs` installs other GitHub Apps of the enterprise on the organization, through the enterprise
installation and without repository access. For example a read-only app for plans. The apps must not request
repository permissions.

- A missing app is installed when the organization is created, and when the list changes.
- The install request needs the client ID of the app. Set it in `additional_app_client_ids`. Without it, the
  provider reads the app by its slug (`GET /apps/{slug}`), which works only for an app that its token can see.
  GitHub returns 404 for an enterprise-owned private app to an installation token: such an app needs its
  client ID.
- When an install fails, the apply fails, and `additional_app_slugs_pending` lists the apps that are not
  installed. The next plan shows a change, also without a change of the configuration, and the next apply
  tries again.
- An existing installation is not changed. A suspended installation stays suspended.
- An app that is removed from the list is not uninstalled.
- The resource does not read the installations: an installation that is removed later is not detected.

```hcl
resource "github_enterprise_organization" "org" {
  # ...
  additional_app_slugs = ["platform-plan-app"]
  additional_app_client_ids = {
    "platform-plan-app" = "Iv23exampleclientid"
  }
}
```

## Example Usage

```hcl
resource "github_enterprise_organization" "org" {
  enterprise_id = data.github_enterprise.enterprise.id
  name          = "some-awesome-org"
  display_name  = "Some Awesome Org"
  description   = "Organization created with terraform"
  billing_email = "jon@winteriscoming.com"
  admin_logins  = [
    "jon-snow"
  ]
}
```

## Argument Reference

- `enterprise_id` - (Required) The ID of the enterprise.
- `name` - (Required) The name of the organization. GitHub names are case-insensitive: a difference in case only is not a change.
- `description` - (Optional) The description of the organization.
- `display_name` - (Optional) The display name of the organization.
- `billing_email` - (Required) The billing email address. It is used only when the organization is created. A later change is not a change: the billing contacts of an enterprise organization are managed at the enterprise level, and a GitHub App cannot change the billing email.
- `admin_logins` - (Required) List of organization owner usernames. An owner that is not in the list becomes a member.
- `additional_app_slugs` - (Optional) Slugs of other GitHub Apps to install on the organization, without repository access. Only used when the provider authenticates as a GitHub App. See [Other GitHub Apps on a new organization](#other-github-apps-on-a-new-organization).
- `additional_app_client_ids` - (Optional) The client IDs of the apps of `additional_app_slugs`, by slug. The provider uses the client ID to install an app. An enterprise-owned private app needs it. The client ID is not secret: it is on the page of the app.

## Attributes Reference

The following additional attributes are exported:

- `id` - The node ID of the organization for use with the v4 API.
- `database_id` - The ID of the organization.
- `app_installation_id` - The ID of the installation of the provider's GitHub App on the organization. Only set when the provider authenticates as a GitHub App.
- `app_setup_pending` - Whether the GitHub App could not yet be set up on the organization after it was created. The next apply finishes the setup.
- `additional_app_slugs_pending` - The apps of `additional_app_slugs` that the last apply could not install. When it is not empty, the next plan shows a change, and the next apply tries again.

## Import

GitHub Enterprise Organization can be imported using the `slug` of the enterprise, combined with the `orgname` of the organization, separated by a `/` character.

```shell
terraform import github_enterprise_organization.org enterp/some-awesome-org
```
