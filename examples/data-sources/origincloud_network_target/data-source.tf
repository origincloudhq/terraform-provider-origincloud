data "origincloud_network_target" "first" {
  name = data.origincloud_network_targets.web.targets[0].name
}

output "instance" {
  value = data.origincloud_network_target.first.instance
}
