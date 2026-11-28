# The newest enabled version of a secret, with its payload: `latest` in place
# of a number, or the secret's own name, which means the same. The payload is
# sensitive, and stored in the state of this configuration.
data "origincloud_secret_manager_secret_version" "latest" {
  name = "projects/my-project-123/regions/eu-central1/secrets/billing-db-password/versions/latest"
}

# One version, by its number.
data "origincloud_secret_manager_secret_version" "first" {
  name = "projects/my-project-123/regions/eu-central1/secrets/billing-db-password/versions/1"
}

output "db_password_version" {
  value = data.origincloud_secret_manager_secret_version.latest.name
}

# Hand the value on without printing it.
output "db_password" {
  value     = data.origincloud_secret_manager_secret_version.latest.payload
  sensitive = true
}
