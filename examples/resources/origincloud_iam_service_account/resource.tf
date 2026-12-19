# A service account is an organization's or a project's: set one of
# organization and project.
resource "origincloud_iam_service_account" "ci" {
  organization = "my-org-123"
  display_name = "CI"
}

resource "origincloud_iam_service_account" "app" {
  project      = "my-project"
  display_name = "App"
  type         = "WORKLOAD"
}

# What is in a service account names the account's own parent.
resource "origincloud_iam_federated_credential" "app" {
  project         = "my-project"
  service_account = origincloud_iam_service_account.app.id
  display_name    = "GitHub Actions"
  issuer          = "https://token.actions.githubusercontent.com"
  audience        = "https://sts.origincloudapis.eu"
  conditions = {
    repository_id = "123456789"
    ref           = "refs/heads/main"
  }
}
