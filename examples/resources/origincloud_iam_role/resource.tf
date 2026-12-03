resource "origincloud_iam_role" "deployer" {
  organization = "my-org-123"
  role_id      = "deployer"
  display_name = "Deployer"
  included_permissions = [
    "//iam.origincloudapis.eu/permissions/pvs.volume.create",
    "//iam.origincloudapis.eu/permissions/pvs.volume.list",
  ]
}
