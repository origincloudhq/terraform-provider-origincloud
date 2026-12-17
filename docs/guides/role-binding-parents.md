---
page_title: "Upgrading role bindings: project is now the parent"
subcategory: ""
description: |-
  What changes in origincloud_iam_role_binding for a configuration written with v0.59.0 or before, which set project or service_account.
---

# Upgrading role bindings: project is now the parent

A role binding is now named by the place it grants on, an organization or a
project. `origincloud_iam_role_binding` takes exactly one of `organization` and
`project`. This breaks configurations written with v0.59.0 or before that set
`project` or `service_account`.

Upgrade from v0.59.0 or before straight to a release that has `project` as the
parent. Don't go through v0.60.0 or a later release without it: they drop
`project` from the state.

## `project`

`project` is now the parent, in place of `organization`, and takes the project's
id rather than its full name. Remove `organization` from a binding that set
`project`, and write the id:

```terraform
# Before.
resource "origincloud_iam_role_binding" "ci" {
  organization = "my-org-123"
  project      = "//resourcemanager.origincloudapis.eu/projects/my-project-123"
  member       = "//iam.origincloudapis.eu/organizations/my-org-123/serviceAccounts/deploy"
  role         = "//iam.origincloudapis.eu/roles/viewer"
}

# After.
resource "origincloud_iam_role_binding" "ci" {
  project = "my-project-123"
  member  = "//iam.origincloudapis.eu/organizations/my-org-123/serviceAccounts/deploy"
  role    = "//iam.origincloudapis.eu/roles/viewer"
}
```

For a project the configuration manages, use its `project_id`:
`project = origincloud_resourcemanager_project.main.project_id`.

The provider upgrades the state: the binding's name becomes
`projects/{project}/roleBindings/{id}`, and the next plan shows no change.
Nothing is replaced. The same holds for the `project` argument of the
`origincloud_iam_role_bindings` data source, which takes the id.

## `service_account`

`service_account` is removed. A binding that limits a role to one service account
lists that account in `resources` instead, on the organization:

```terraform
# Before.
resource "origincloud_iam_role_binding" "token_creator" {
  organization    = "my-org-123"
  service_account = origincloud_iam_service_account.deploy.id
  member          = "//iam.origincloudapis.eu/organizations/my-org-123/serviceAccounts/ci"
  role            = "//iam.origincloudapis.eu/roles/iam.service-account-token-creator"
}

# After.
resource "origincloud_iam_role_binding" "token_creator" {
  organization = "my-org-123"
  resources    = [origincloud_iam_service_account.deploy.id]
  member       = "//iam.origincloudapis.eu/organizations/my-org-123/serviceAccounts/ci"
  role         = "//iam.origincloudapis.eu/roles/iam.service-account-token-creator"
}
```

**Add `resources` when you remove `service_account`.** A binding without
`resources` covers the whole organization. Read the plan before applying it: an
update that removes an entry from `resources`, or empties it, widens what the
member can do.

The state keeps the binding, without `service_account`, as an organization
binding. If the plan shows that the binding is to be created, the one in the
state no longer exists; apply it as written above.
