# A connection is imported by its full resource name, or its relative one. The
# API never returns its preshared key again, so an imported connection has
# none: set rotation_triggers to rotate the key, which stores the new one.
terraform import origincloud_network_vpn_connection.office //network.origincloudapis.eu/projects/my-project-123/zones/eu-central1-az1/vpnConnections/vpn-1a2b3c
