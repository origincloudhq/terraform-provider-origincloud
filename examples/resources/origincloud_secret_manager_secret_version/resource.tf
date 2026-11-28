resource "origincloud_secret_manager_secret" "db" {
  project   = "my-project-123"
  region    = "eu-central1"
  secret_id = "billing-db-password"
}

# The secret's value, which needs Terraform 1.11 or later (OpenTofu 1.11 or
# later) for payload_wo: a write-only argument is sent to the API and is never
# in the plan or the state. A version never changes, so a new value is a new
# version: change payload_wo_version to add one, which replaces this resource,
# and makes the new version the secret's latest.
resource "origincloud_secret_manager_secret_version" "db" {
  project = origincloud_secret_manager_secret.db.project
  region  = origincloud_secret_manager_secret.db.region
  secret  = origincloud_secret_manager_secret.db.id

  # An ephemeral value, such as a generated password or a secret read from
  # another store, keeps the payload out of every file Terraform writes.
  payload_wo         = ephemeral.random_password.db.result
  payload_wo_version = 1

  # A disabled version keeps its payload, which can't be read until it is
  # enabled again. Changed in place.
  enabled = true
}

ephemeral "random_password" "db" {
  length = 32
}

# Without write-only arguments, payload stores the value in the state, in plain
# text, where anyone who can read the state can read it. Set exactly one of
# payload and payload_wo.
# resource "origincloud_secret_manager_secret_version" "legacy" {
#   project = origincloud_secret_manager_secret.db.project
#   region  = origincloud_secret_manager_secret.db.region
#   secret  = origincloud_secret_manager_secret.db.id
#   payload = var.db_password
# }
