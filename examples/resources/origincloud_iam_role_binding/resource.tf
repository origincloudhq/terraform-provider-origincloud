# A role granted on the whole organization, and so on every project in it.
resource "origincloud_iam_role_binding" "auditor" {
  organization = "my-org-123"
  member       = "//iam.origincloudapis.eu/organizations/my-org-123/serviceAccounts/audit"
  role         = "//iam.origincloudapis.eu/roles/viewer"
}

# A role granted on one project alone. project takes the project's id, not
# its full name.
resource "origincloud_iam_role_binding" "ci_project" {
  project = "my-project-123"
  member  = "//iam.origincloudapis.eu/organizations/my-org-123/serviceAccounts/deploy"
  role    = "//iam.origincloudapis.eu/roles/viewer"
}

# A role limited to one secret: the member holds it on this secret alone, and
# on nothing else in the project. Use a role that holds the permissions the
# member needs on a secret, such as secretmanager.secret_version.access to
# read its payload (see the origincloud_secret_manager_secret_version data
# source). resources takes the secret's id, its full resource name.
resource "origincloud_secret_manager_secret" "db" {
  project   = "my-project-123"
  region    = "eu-central1"
  secret_id = "billing-db-password"
}

variable "secret_reader_role" {
  type        = string
  description = "The full name of a role that holds secretmanager.secret_version.access, //iam.origincloudapis.eu/roles/{role}."
}

resource "origincloud_iam_role_binding" "billing_reader" {
  project   = "my-project-123"
  member    = "//iam.origincloudapis.eu/organizations/my-org-123/serviceAccounts/billing"
  role      = var.secret_reader_role
  resources = [origincloud_secret_manager_secret.db.id]
}

# A member who may get an access token for one service account, and for no
# other.
resource "origincloud_iam_service_account" "deploy" {
  organization = "my-org-123"
  display_name = "Deploy"
}

resource "origincloud_iam_role_binding" "deploy_token_creator" {
  organization = "my-org-123"
  member       = "//iam.origincloudapis.eu/organizations/my-org-123/serviceAccounts/ci"
  role         = "//iam.origincloudapis.eu/roles/iam.service-account-token-creator"
  resources    = [origincloud_iam_service_account.deploy.id]
}
