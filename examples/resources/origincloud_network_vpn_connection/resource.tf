resource "origincloud_network_vpc" "main" {
  project = "my-project-123"
  region  = "eu-central1"
}

# The tunnel's public address. It stays allocated when the connection is
# deleted, and is the connection's alone while it exists.
resource "origincloud_network_floating_ip" "vpn" {
  project = "my-project-123"
  zone    = "eu-central1-az1"
}

resource "origincloud_network_vpn_gateway" "main" {
  project = "my-project-123"
  zone    = "eu-central1-az1"
  vpc     = origincloud_network_vpc.main.id
}

# Your end: the public key of the WireGuard peer on your network.
resource "origincloud_network_customer_gateway" "office" {
  project              = "my-project-123"
  region               = "eu-central1"
  wireguard_public_key = "xTIBA5rboUvnH4htodjb6e697QjLERt1NAB4mZqp8Dg="
  display_name         = "Office"
}

resource "origincloud_network_vpn_connection" "office" {
  project          = "my-project-123"
  zone             = "eu-central1-az1"
  vpn_gateway      = origincloud_network_vpn_gateway.main.id
  customer_gateway = origincloud_network_customer_gateway.office.id
  floating_ip      = origincloud_network_floating_ip.vpn.id
  type             = "WIREGUARD"
  remote_prefixes  = ["192.168.10.0/24"]

  # Change a value to rotate the connection's key in place: the connection
  # isn't replaced, and its tunnel is down until your end has the new key.
  rotation_triggers = { version = "1" }
}

# Traffic for the network behind the tunnel leaves through the gateway.
resource "origincloud_network_route_table" "main" {
  project = "my-project-123"
  region  = "eu-central1"
  vpc     = origincloud_network_vpc.main.id
}

resource "origincloud_network_route" "office" {
  project     = "my-project-123"
  region      = "eu-central1"
  route_table = origincloud_network_route_table.main.id
  destination = "192.168.10.0/24"
  vpn_gateway = origincloud_network_vpn_gateway.main.id
}

# The preshared key is returned once, by the create and by a key rotation, and
# Terraform keeps it in the state, as a sensitive value: whoever can read the
# state can read the key. Read it with
#
#   terraform output -raw preshared_key
#
# and give it, with the endpoint and the gateway's public key, to your end.
# An imported connection has no key: rotate it with `rotation_triggers`.
output "preshared_key" {
  value     = origincloud_network_vpn_connection.office.pre_shared_key
  sensitive = true
}

output "wireguard_endpoint" {
  value = origincloud_network_vpn_connection.office.wireguard_endpoint
}

output "wireguard_public_key" {
  value = origincloud_network_vpn_connection.office.wireguard_public_key
}
