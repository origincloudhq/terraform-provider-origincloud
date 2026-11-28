# One version of a secret, by its resource name; `latest` names the newest
# enabled one. Its state and times, never its payload.
data "origincloud_secret_manager_secret_version" "latest" {
  name = "projects/my-project-123/regions/eu-central1/secrets/billing-db-password/versions/latest"
}
