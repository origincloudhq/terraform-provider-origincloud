# A secret version is imported by its full resource name, or its relative one.
# The API never returns the payload, so the first plan after an import shows the
# payload and payload_wo_version as a change, which replaces the version.
terraform import origincloud_secret_manager_secret_version.db //secretmanager.origincloudapis.eu/projects/my-project-123/regions/eu-central1/secrets/billing-db-password/versions/1
