# Changelog

Changes that need action when upgrading the provider.

## Unreleased

### Breaking: role bindings are an organization's or a project's

See [Upgrading role bindings](docs/guides/role-binding-parents.md).

- `origincloud_iam_role_binding` takes exactly one of `organization` and
  `project`. `project` is now the binding's parent, in place of
  `organization`, and takes the project's id, not its full name. The state of a
  binding with `project` is upgraded without a replacement.
- `service_account` is removed. List the service account in `resources` of an
  organization binding instead.
- `origincloud_iam_role_bindings` takes `organization`, `project` or both.

The releases from v0.60.0 to the one before this change have neither `project`
nor `service_account`, and can't create a binding in a project. Upgrade from
v0.59.0 or before straight past them.
