resource "origincloud_compute_key_pair" "admin" {
  project = "my-project-123"
}

# Launched from its own arguments.
resource "origincloud_compute_instance" "web" {
  project            = "my-project-123"
  zone               = "eu-central1-az1"
  instance_type      = "//compute.origincloudapis.eu/instanceTypes/gp1.core.2"
  image_family       = "//compute.origincloudapis.eu/imageFamilies/ubuntu-24-04-minimal"
  key_pair           = origincloud_compute_key_pair.admin.id
  network_interfaces = ["//network.origincloudapis.eu/projects/my-project-123/zones/eu-central1-az1/networkInterfaces/eni-1a2b3c"]
  tags               = { "origin:name" = "web" }
}

# Launched from version 1 of a launch template, with its own tags over the
# version's. `@default` and `@latest` name the template's default and newest
# version; a bare name is its default.
resource "origincloud_compute_launch_template" "web" {
  project = "my-project-123"
  launch_template_data = {
    instance_type = "//compute.origincloudapis.eu/instanceTypes/gp1.core.2"
    image_family  = "//compute.origincloudapis.eu/imageFamilies/ubuntu-24-04-minimal"
    key_pair      = origincloud_compute_key_pair.admin.id
  }
}

resource "origincloud_compute_instance" "from_template" {
  project            = "my-project-123"
  zone               = "eu-central1-az1"
  launch_template    = "${origincloud_compute_launch_template.web.id}@1"
  network_interfaces = ["//network.origincloudapis.eu/projects/my-project-123/zones/eu-central1-az1/networkInterfaces/eni-4d5e6f"]
  tags               = { "origin:name" = "from-template" }
}

# With cloud-init user data, read at the first boot. Anyone on the instance can
# read it, so it is no place for a secret. Changing it replaces a running
# instance; a stopped one changes in place. `user_data_base64` takes data that
# isn't text, such as gzip: `user_data_base64 = filebase64("cloud-config.gz")`.
resource "origincloud_compute_instance" "with_user_data" {
  project            = "my-project-123"
  zone               = "eu-central1-az1"
  instance_type      = "//compute.origincloudapis.eu/instanceTypes/gp1.core.2"
  image_family       = "//compute.origincloudapis.eu/imageFamilies/ubuntu-24-04-minimal"
  key_pair           = origincloud_compute_key_pair.admin.id
  network_interfaces = ["//network.origincloudapis.eu/projects/my-project-123/zones/eu-central1-az1/networkInterfaces/eni-7a8b9c"]
  user_data          = <<-EOT
    #cloud-config
    packages:
      - nginx
  EOT
}
