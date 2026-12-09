# The instances the group's selector matches, which the platform keeps: a
# target is read, never created.
data "origincloud_network_targets" "web" {
  project      = "my-project-123"
  region       = "eu-central1"
  target_group = origincloud_network_target_group.web.id
}

output "unhealthy" {
  value = [for t in data.origincloud_network_targets.web.targets : t.instance if t.health.state == "UNHEALTHY"]
}
