# Changelog

Changes that need action when upgrading the provider.

## Unreleased

### An instance type's `cpu_allocation_mode` is `DEDICATED` or `BURST`

`cpu_allocation_mode` of the `origincloud_compute_instance_type` and
`origincloud_compute_instance_types` data sources is now `DEDICATED` or `BURST`,
no longer `core` or `shared`. A configuration that compares it with the old
values has to compare with the new ones.

### Kubernetes versions are upgraded in place

A changed `kubernetes_version` on `origincloud_kubernetes_cluster` or
`origincloud_kubernetes_node_pool` no longer replaces the resource: it upgrades
it, by one minor version at a time, which can't be undone. A change that skips a
minor version or goes back, which replaced the resource before, is now refused
by the API. Upgrade the cluster first, then its node pools.

A node pool's upgrade runs one extra node meanwhile, and the apply waits for it.
One that pauses fails the apply with the API's message; the pool then keeps the
new version and stays `UPDATING`, so a later plan doesn't replace it.

### Service accounts of a project

- `origincloud_iam_service_account` and `origincloud_iam_service_accounts` take
  `organization` or `project`, exactly one.
- `origincloud_iam_federated_credential` and its list, and the lists of a
  service account's keys and HMAC keys, take `project` in place of
  `organization` for a project's service account.

A configuration that sets `organization` needs no change.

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
