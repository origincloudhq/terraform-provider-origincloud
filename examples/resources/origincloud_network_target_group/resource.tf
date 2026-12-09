resource "origincloud_network_vpc" "main" {
  project = "my-project-123"
  region  = "eu-central1"
}

resource "origincloud_network_subnet" "web" {
  project = "my-project-123"
  zone    = "eu-central1-az1"
  vpc     = origincloud_network_vpc.main.id
}

resource "origincloud_network_network_interface" "web" {
  project = "my-project-123"
  zone    = "eu-central1-az1"
  subnet  = origincloud_network_subnet.web.id
}

resource "origincloud_compute_key_pair" "admin" {
  project = "my-project-123"
}

# The group's targets are the instances that carry every tag of its selector,
# in the group's project and with a network interface in its VPC. No target is
# registered: tagging an instance makes it one, and removing the tag drains it
# for `deregistration_delay` and then takes it out of the group. Changing
# the selector updates the group in place.
resource "origincloud_network_target_group" "web" {
  project         = "my-project-123"
  region          = "eu-central1"
  vpc             = origincloud_network_vpc.main.id
  protocol        = "TCP"
  port            = 8080
  target_selector = { role = "web", env = "prod" }

  deregistration_delay = "60s"
  health_check = {
    protocol = "HTTP"
    path     = "/healthz"
  }
}

# An instance with the selector's tags is a target of the group.
resource "origincloud_compute_instance" "web" {
  project            = "my-project-123"
  zone               = "eu-central1-az1"
  instance_type      = "//compute.origincloudapis.eu/instanceTypes/gp1.core.2"
  image_family       = "//compute.origincloudapis.eu/imageFamilies/ubuntu-24-04-minimal"
  key_pair           = origincloud_compute_key_pair.admin.id
  network_interfaces = [origincloud_network_network_interface.web.id]
  tags               = { "origin:name" = "web", role = "web", env = "prod" }
}

# So is every instance launched from a launch template whose recipe carries
# them.
resource "origincloud_compute_launch_template" "web" {
  project = "my-project-123"

  launch_template_data = {
    instance_type = "//compute.origincloudapis.eu/instanceTypes/gp1.core.2"
    image_family  = "//compute.origincloudapis.eu/imageFamilies/ubuntu-24-04-minimal"
    key_pair      = origincloud_compute_key_pair.admin.id
    tags          = { role = "web", env = "prod" }
  }
}
