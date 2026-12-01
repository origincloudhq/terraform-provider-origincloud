package provider

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

// vpnConfig returns a site-to-site VPN calling fake: a VPN gateway in a VPC,
// a WireGuard customer gateway, a connection on its own floating IP whose
// tags are tags and whose rotation triggers are triggers (a map, or ""), and
// a route to the gateway for the network behind it.
func vpnConfig(fake *fakeNetwork, tags, triggers string) string {
	if triggers != "" {
		triggers = "rotation_triggers = " + triggers
	}
	return networkProvider(fake) + fmt.Sprintf(`
resource "origincloud_network_floating_ip" "vpn" {
  project = local.project
  zone    = local.zone
}

resource "origincloud_network_vpn_gateway" "main" {
  project = local.project
  zone    = local.zone
  vpc     = origincloud_network_vpc.main.id
}

resource "origincloud_network_customer_gateway" "office" {
  project              = local.project
  region               = local.region
  wireguard_public_key = "wgpub-office"
  display_name         = "Office"
}

resource "origincloud_network_vpn_connection" "office" {
  project          = local.project
  zone             = local.zone
  vpn_gateway      = origincloud_network_vpn_gateway.main.id
  customer_gateway = origincloud_network_customer_gateway.office.id
  floating_ip      = origincloud_network_floating_ip.vpn.id
  type             = "WIREGUARD"
  remote_prefixes  = ["10.50.0.0/16"]
  tags             = %s
  %s
}

resource "origincloud_network_route_table" "vpn" {
  project = local.project
  region  = local.region
  vpc     = origincloud_network_vpc.main.id
}

resource "origincloud_network_route" "office" {
  project     = local.project
  region      = local.region
  route_table = origincloud_network_route_table.vpn.id
  destination = "10.50.0.0/16"
  vpn_gateway = origincloud_network_vpn_gateway.main.id
}
`, tags, triggers)
}

// rotations returns the key rotations fake received.
func (f *fakeNetwork) rotations() int {
	n := 0
	for _, call := range f.mutations() {
		if strings.HasSuffix(call, ":rotateKey") {
			n++
		}
	}
	return n
}

func checkRotations(fake *fakeNetwork, want int) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if got := fake.rotations(); got != want {
			return fmt.Errorf("the key was rotated %d times, not %d", got, want)
		}
		return nil
	}
}

func TestAVPNConnectionKeepsItsKeyAndRotatesItInPlace(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeNetwork(t)
	const connection = "origincloud_network_vpn_connection.office"

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{
			// The create's answer is the only one with the key, which is in the
			// state, sensitive; the plan after it is empty.
			{
				Config: vpnConfig(fake, `{ env = "test" }`, ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestMatchResourceAttr("origincloud_network_vpn_gateway.main", "name", regexp.MustCompile("^"+networkZone+"/vpnGateways/vgw-[0-9]+$")),
					resource.TestCheckResourceAttr("origincloud_network_vpn_gateway.main", "state", "ACTIVE"),
					resource.TestCheckResourceAttr("origincloud_network_customer_gateway.office", "display_name", "Office"),
					resource.TestMatchResourceAttr("origincloud_network_customer_gateway.office", "name", regexp.MustCompile("^"+networkRegion+"/customerGateways/cgw-[0-9]+$")),
					checkFullName(connection),
					resource.TestCheckResourceAttrPair(connection, "floating_ip", "origincloud_network_floating_ip.vpn", "id"),
					resource.TestCheckResourceAttr(connection, "pre_shared_key", "psk-1"),
					resource.TestCheckResourceAttr(connection, "wireguard_public_key", "wgpub-1"),
					resource.TestMatchResourceAttr(connection, "wireguard_endpoint", regexp.MustCompile(`^203\.0\.113\.[0-9]+:51820$`)),
					resource.TestCheckResourceAttr(connection, "tunnel_state", "DOWN"),
					resource.TestCheckResourceAttrPair("origincloud_network_route.office", "vpn_gateway", "origincloud_network_vpn_gateway.main", "id"),
					resource.TestCheckNoResourceAttr("origincloud_network_route.office", "internet_gateway"),
					resource.TestCheckNoResourceAttr("origincloud_network_route.office", "nat_gateway"),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectSensitiveValue(connection, tfjsonpath.New("pre_shared_key")),
				},
			},
			// A refresh doesn't empty it: the API answers without it.
			{
				RefreshState: true,
				Check:        resource.TestCheckResourceAttr(connection, "pre_shared_key", "psk-1"),
			},
			// Another change leaves the key as it is.
			{
				Config: vpnConfig(fake, `{ env = "prod" }`, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(connection, plancheck.ResourceActionUpdate),
					plancheck.ExpectKnownValue(connection, tfjsonpath.New("pre_shared_key"), knownvalue.StringExact("psk-1")),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(connection, "tags.env", "prod"),
					resource.TestCheckResourceAttr(connection, "pre_shared_key", "psk-1"),
					checkRotations(fake, 0),
				),
			},
			// The first triggers rotate the key, in place: the key and the
			// WireGuard public key are unknown in the plan, and new after.
			{
				Config: vpnConfig(fake, `{ env = "prod" }`, `{ version = "1" }`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(connection, plancheck.ResourceActionUpdate),
					plancheck.ExpectUnknownValue(connection, tfjsonpath.New("pre_shared_key")),
					plancheck.ExpectUnknownValue(connection, tfjsonpath.New("wireguard_public_key")),
					plancheck.ExpectResourceAction("origincloud_network_floating_ip.vpn", plancheck.ResourceActionNoop),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(connection, "pre_shared_key", "psk-2"),
					resource.TestCheckResourceAttr(connection, "wireguard_public_key", "wgpub-2"),
					resource.TestCheckResourceAttr(connection, "rotation_triggers.version", "1"),
					checkRotations(fake, 1),
				),
			},
			// The same triggers rotate nothing, and a refresh keeps the key.
			{
				RefreshState: true,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(connection, "pre_shared_key", "psk-2"),
					checkRotations(fake, 1),
				),
			},
			{
				Config: vpnConfig(fake, `{ env = "prod" }`, `{ version = "2" }`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(connection, plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(connection, "pre_shared_key", "psk-3"),
					resource.TestCheckResourceAttr(connection, "wireguard_public_key", "wgpub-3"),
					checkRotations(fake, 2),
				),
			},
			// Taking the triggers away leaves the key.
			{
				Config: vpnConfig(fake, `{ env = "prod" }`, ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(connection, "pre_shared_key", "psk-3"),
					checkRotations(fake, 2),
				),
			},
			// An imported connection has neither the key nor the triggers.
			{
				ResourceName:            connection,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"pre_shared_key", "rotation_triggers"},
			},
			{ResourceName: "origincloud_network_vpn_gateway.main", ImportState: true, ImportStateVerify: true},
			{ResourceName: "origincloud_network_customer_gateway.office", ImportState: true, ImportStateVerify: true},
		},
		// The connection goes before the gateways and the floating IP it holds.
		CheckDestroy: checkNetworkDestroyed(fake),
	})
}

func TestAFloatingIPAnotherConnectionHoldsIsRefused(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeNetwork(t)
	other := `
resource "origincloud_network_vpn_connection" "other" {
  project          = local.project
  zone             = local.zone
  vpn_gateway      = origincloud_network_vpn_gateway.main.id
  customer_gateway = origincloud_network_customer_gateway.office.id
  floating_ip      = origincloud_network_floating_ip.vpn.id
  type             = "WIREGUARD"
  remote_prefixes  = ["10.60.0.0/16"]
  depends_on       = [origincloud_network_vpn_connection.office]
}
`

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{{
			// The message is the API's, as sent.
			Config:      vpnConfig(fake, `{}`, "") + other,
			ExpectError: regexp.MustCompile(`is held by`),
		}},
	})
}
