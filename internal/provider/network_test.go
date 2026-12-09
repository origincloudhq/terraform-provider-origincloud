package provider

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

const (
	networkRegion = "projects/p-1/regions/eu-central1"
	networkZone   = "projects/p-1/zones/eu-central1-az1"
)

// networkProvider configures the provider calling fake, and the project,
// region and zone the network's resources are in.
func networkProvider(fake *fakeNetwork) string {
	return fmt.Sprintf(`
provider "origincloud" {
  endpoint = %q
}

locals {
  project = "p-1"
  region  = "eu-central1"
  zone    = "eu-central1-az1"
}

resource "origincloud_network_vpc" "main" {
  project = local.project
  region  = local.region
  tags    = { env = "test" }
}

resource "origincloud_network_subnet" "web" {
  project = local.project
  zone    = local.zone
  vpc     = origincloud_network_vpc.main.id
}
`, fake.URL)
}

// topologyConfig returns a network calling fake: a VPC whose tags are
// vpcTags, with a subnet, an internet gateway and a route table that sends
// the subnet's traffic to the internet through it, a security group with
// an SSH rule from sshFrom, and an ACL with an HTTPS rule for the subnet.
func topologyConfig(fake *fakeNetwork, vpcTags, sshFrom string) string {
	return strings.Replace(networkProvider(fake), `tags    = { env = "test" }`, "tags    = "+vpcTags, 1) + fmt.Sprintf(`
resource "origincloud_network_internet_gateway" "main" {
  project = local.project
  region  = local.region
  vpc     = origincloud_network_vpc.main.id
}

resource "origincloud_network_route_table" "public" {
  project = local.project
  region  = local.region
  vpc     = origincloud_network_vpc.main.id
}

resource "origincloud_network_route" "default" {
  project          = local.project
  region           = local.region
  route_table      = origincloud_network_route_table.public.id
  destination      = "0.0.0.0/0"
  internet_gateway = origincloud_network_internet_gateway.main.id
}

resource "origincloud_network_route_table_association" "web" {
  project     = local.project
  zone        = local.zone
  subnet      = origincloud_network_subnet.web.id
  route_table = origincloud_network_route_table.public.id
}

resource "origincloud_network_security_group" "web" {
  project = local.project
  region  = local.region
  vpc     = origincloud_network_vpc.main.id
}

resource "origincloud_network_security_group_rule" "ssh" {
  project        = local.project
  region         = local.region
  security_group = origincloud_network_security_group.web.id
  direction      = "INGRESS"
  protocol       = "TCP"
  first_port     = 22
  cidr_block     = %q
  description    = "SSH from the office"
}

resource "origincloud_network_acl" "web" {
  project = local.project
  region  = local.region
  vpc     = origincloud_network_vpc.main.id
}

resource "origincloud_network_acl_rule" "https" {
  project    = local.project
  region     = local.region
  acl        = origincloud_network_acl.web.id
  direction  = "INGRESS"
  priority   = 100
  protocol   = "TCP"
  first_port = 443
  cidr_block = "0.0.0.0/0"
  action     = "ACCEPT"
}

resource "origincloud_network_acl_association" "web" {
  project = local.project
  zone    = local.zone
  subnet  = origincloud_network_subnet.web.id
  acl     = origincloud_network_acl.web.id
}
`, sshFrom)
}

// checkNetworkAssociationName checks that the association at address is named
// in the resource at parent, after the id of the resource at named.
func checkNetworkAssociationName(address, parent, collection, named string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		name := func(address string) string {
			if r := s.RootModule().Resources[address]; r != nil {
				return r.Primary.Attributes["name"]
			}
			return ""
		}
		if want := name(parent) + "/" + collection + "/" + path.Base(name(named)); name(address) != want {
			return fmt.Errorf("%s is named %q, not %q", address, name(address), want)
		}
		return nil
	}
}

// checkNetworkDestroyed checks that fake holds nothing, and refused no
// delete on the way.
func checkNetworkDestroyed(fake *fakeNetwork) resource.TestCheckFunc {
	return func(*terraform.State) error {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		for name := range fake.resources {
			return fmt.Errorf("%s wasn't deleted", name)
		}
		if len(fake.refused) > 0 {
			return fmt.Errorf("deletes of resources in use were refused: %v", fake.refused)
		}
		return nil
	}
}

func TestANetworkIsCreatedUpdatedReplacedAndDestroyedInDependencyOrder(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeNetwork(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{
			// Created in the order the references give; the plan after it
			// is empty, which the test framework checks after every step.
			{
				Config: topologyConfig(fake, `{ env = "test" }`, "198.51.100.0/24"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestMatchResourceAttr("origincloud_network_vpc.main", "name", regexp.MustCompile("^"+networkRegion+"/vpcs/vpc-[0-9]+$")),
					checkFullName("origincloud_network_vpc.main"),
					// Left out, the range is the one the API chose.
					resource.TestCheckResourceAttr("origincloud_network_vpc.main", "ipv4_cidr_block", "172.16.0.0/16"),
					resource.TestCheckResourceAttr("origincloud_network_vpc.main", "subnet_ipv4_prefix_length", "20"),
					resource.TestCheckResourceAttr("origincloud_network_vpc.main", "create_time", "2026-11-01T12:00:00Z"),
					resource.TestMatchResourceAttr("origincloud_network_subnet.web", "name", regexp.MustCompile("^"+networkZone+"/subnets/subnet-[0-9]+$")),
					resource.TestCheckResourceAttrPair("origincloud_network_subnet.web", "vpc", "origincloud_network_vpc.main", "id"),
					resource.TestCheckResourceAttr("origincloud_network_subnet.web", "ipv4_cidr_block", "172.16.0.0/20"),
					resource.TestCheckResourceAttr("origincloud_network_subnet.web", "ipv4_gateway", "172.16.0.1"),
					resource.TestCheckResourceAttr("origincloud_network_subnet.web", "ipv4_dns_servers.0", "172.16.0.1"),
					resource.TestCheckResourceAttr("origincloud_network_route_table.public", "local_routes.0", "172.16.0.0/16"),
					resource.TestCheckResourceAttrPair("origincloud_network_route.default", "internet_gateway", "origincloud_network_internet_gateway.main", "id"),
					resource.TestCheckNoResourceAttr("origincloud_network_route.default", "nat_gateway"),
					checkNetworkAssociationName("origincloud_network_route_table_association.web", "origincloud_network_subnet.web", "routeTableAssociations", "origincloud_network_route_table.public"),
					resource.TestCheckResourceAttr("origincloud_network_security_group_rule.ssh", "cidr_block", "198.51.100.0/24"),
					resource.TestCheckResourceAttr("origincloud_network_security_group_rule.ssh", "last_port", "0"),
					resource.TestCheckNoResourceAttr("origincloud_network_security_group_rule.ssh", "peer_security_group"),
					resource.TestCheckNoResourceAttr("origincloud_network_security_group_rule.ssh", "same_group"),
					resource.TestCheckResourceAttr("origincloud_network_acl_rule.https", "action", "ACCEPT"),
					checkNetworkAssociationName("origincloud_network_acl_association.web", "origincloud_network_subnet.web", "aclAssociations", "origincloud_network_acl.web"),
				),
			},
			// What the associations and the gateway set on the VPC and the
			// subnet, created before them, is read at the next refresh.
			{
				RefreshState: true,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair("origincloud_network_vpc.main", "internet_gateway", "origincloud_network_internet_gateway.main", "id"),
					resource.TestCheckResourceAttr("origincloud_network_vpc.main", "available_subnet_count", "15"),
					resource.TestCheckResourceAttrPair("origincloud_network_subnet.web", "route_table", "origincloud_network_route_table.public", "id"),
					resource.TestCheckResourceAttrPair("origincloud_network_subnet.web", "acl", "origincloud_network_acl.web", "id"),
				),
			},
			// A tag is updated in place, and nothing else changes.
			{
				Config: topologyConfig(fake, `{ env = "prod" }`, "198.51.100.0/24"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("origincloud_network_vpc.main", plancheck.ResourceActionUpdate),
					plancheck.ExpectResourceAction("origincloud_network_subnet.web", plancheck.ResourceActionNoop),
					plancheck.ExpectResourceAction("origincloud_network_security_group_rule.ssh", plancheck.ResourceActionNoop),
				}},
				Check: resource.TestCheckResourceAttr("origincloud_network_vpc.main", "tags.env", "prod"),
			},
			// An immutable attribute replaces the rule alone.
			{
				Config: topologyConfig(fake, `{ env = "prod" }`, "203.0.113.0/24"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("origincloud_network_security_group_rule.ssh", plancheck.ResourceActionDestroyBeforeCreate),
					plancheck.ExpectResourceAction("origincloud_network_security_group.web", plancheck.ResourceActionNoop),
				}},
				Check: resource.TestCheckResourceAttr("origincloud_network_security_group_rule.ssh", "cidr_block", "203.0.113.0/24"),
			},
			// Adopted by name: regional, zonal and nested resources.
			{
				ResourceName:      "origincloud_network_vpc.main",
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				ResourceName:      "origincloud_network_security_group_rule.ssh",
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				ResourceName:      "origincloud_network_acl_association.web",
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				ResourceName:  "origincloud_network_route.default",
				ImportState:   true,
				ImportStateId: networkRegion + "/routes/route-1",
				ExpectError:   regexp.MustCompile(`isn't a name of the form\s+projects/\{project\}/regions/\{region\}/routeTables/\{route_table\}/routes/\{route\}`),
			},
		},
		// The API refuses to delete a resource another is in or refers to,
		// such as a VPC that isn't empty: the order Terraform derives from
		// the references deletes the VPC last.
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			checkNetworkDestroyed(fake),
			func(*terraform.State) error {
				calls := fake.mutations()
				if last := calls[len(calls)-1]; !strings.HasPrefix(last, "DELETE "+networkRegion+"/vpcs/") {
					return fmt.Errorf("the last mutation was %q, not the VPC's delete", last)
				}
				return nil
			},
		),
	})
}

func TestARefusedDeleteOfAVPCThatIsntEmptyReachesTheUser(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeNetwork(t)
	// The subnet names the VPC rather than referring to it, so nothing
	// orders the VPC's delete after the subnet's but depends_on.
	subnet := func(dependsOn string) string {
		return fmt.Sprintf(`
provider "origincloud" {
  endpoint = %q
}

resource "origincloud_network_subnet" "web" {
  project = "p-1"
  zone    = "eu-central1-az1"
  vpc     = "//network.origincloudapis.eu/%s/vpcs/vpc-1"
  %s
}
`, fake.URL, networkRegion, dependsOn)
	}
	both := subnet(`depends_on = [origincloud_network_vpc.main]`) + `
resource "origincloud_network_vpc" "main" {
  project = "p-1"
  region  = "eu-central1"
}
`

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{
			{Config: both},
			{
				Config: subnet(""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("origincloud_network_vpc.main", plancheck.ResourceActionDestroy),
				}},
				ExpectError: regexp.MustCompile(`vpcs/vpc-1\s+isn't empty:\s+projects/p-1/zones/eu-central1-az1/subnets/subnet-2\s+is in it`),
			},
			// The VPC stays in the state, and is deleted after the subnet.
			{Config: both},
		},
		CheckDestroy: func(*terraform.State) error {
			fake.mu.Lock()
			defer fake.mu.Unlock()
			if len(fake.resources) > 0 || !slices.Equal(fake.refused, []string{networkRegion + "/vpcs/vpc-1"}) {
				return fmt.Errorf("left %d resources; refused %v", len(fake.resources), fake.refused)
			}
			return nil
		},
	})
}

// peersConfig returns a configuration of the provider calling fake, with a
// VPC, a subnet, two security groups, web and lb, rules of web admitting
// lb, whose peer is fromLB, and its own members, and the rules in extra.
func peersConfig(fake *fakeNetwork, fromLB, extra string) string {
	return networkProvider(fake) + fmt.Sprintf(`
resource "origincloud_network_security_group" "web" {
  project = local.project
  region  = local.region
  vpc     = origincloud_network_vpc.main.id
}

resource "origincloud_network_security_group" "lb" {
  project = local.project
  region  = local.region
  vpc     = origincloud_network_vpc.main.id
}

resource "origincloud_network_security_group_rule" "from_lb" {
  project        = local.project
  region         = local.region
  security_group = origincloud_network_security_group.web.id
  direction      = "INGRESS"
  protocol       = "TCP"
  first_port     = 8080
  %s
}

resource "origincloud_network_security_group_rule" "within" {
  project        = local.project
  region         = local.region
  security_group = origincloud_network_security_group.web.id
  direction      = "INGRESS"
  protocol       = "ALL"
  same_group     = true
}
%s`, fromLB, extra)
}

// extraSecurityGroupRule returns a rule of the web group admitting peer.
func extraSecurityGroupRule(peer string) string {
	return fmt.Sprintf(`
resource "origincloud_network_security_group_rule" "extra" {
  project        = local.project
  region         = local.region
  security_group = origincloud_network_security_group.web.id
  direction      = "INGRESS"
  protocol       = "TCP"
  first_port     = 443
  %s
}
`, peer)
}

// A child's parent attribute takes the parent's id, its full resource
// name, like every other reference: the request is built from the parent's
// relative name, the state holds the full one, and an import has it too.
func TestAChildTakesItsParentsId(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeNetwork(t)
	const rule = "origincloud_network_security_group_rule.from_lb"
	config := peersConfig(fake, `peer_security_group = origincloud_network_security_group.lb.id`, "") + `
data "origincloud_network_security_group_rules" "web" {
  project        = local.project
  region         = local.region
  security_group = origincloud_network_security_group.web.id
  depends_on     = [origincloud_network_security_group_rule.from_lb]
}
`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair(rule, "security_group", "origincloud_network_security_group.web", "id"),
					resource.TestMatchResourceAttr(rule, "security_group", regexp.MustCompile(`^//network\.origincloudapis\.eu/projects/p-1/regions/eu-central1/securityGroups/sg-[0-9]+$`)),
					// The name is relative, with the group's name in it.
					resource.TestMatchResourceAttr(rule, "name", regexp.MustCompile(`^projects/p-1/regions/eu-central1/securityGroups/sg-[0-9]+/rules/`)),
					resource.TestCheckResourceAttr("data.origincloud_network_security_group_rules.web", "security_group_rules.#", "2"),
					func(*terraform.State) error {
						// The path is the group's relative name, not its full one.
						for _, call := range fake.mutations() {
							if strings.Contains(call, "//") {
								return fmt.Errorf("a request for %q", call)
							}
						}
						if !slices.ContainsFunc(fake.mutations(), func(call string) bool {
							return strings.HasPrefix(call, "POST projects/p-1/regions/eu-central1/securityGroups/sg-") && strings.HasSuffix(call, "/rules")
						}) {
							return fmt.Errorf("no rule was created in a group: %v", fake.mutations())
						}
						return nil
					},
				),
			},
			// Imported by its full name, it has the parent's full name too.
			{
				Config:            config,
				ResourceName:      rule,
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
		CheckDestroy: checkNetworkDestroyed(fake),
	})
}

// Any other form of a parent, which a configuration written before took,
// is refused at the plan with a message that points at the parent's id.
func TestAParentThatIsNotAFullNameIsRefusedAtThePlan(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeNetwork(t)
	const group = "projects/p-1/regions/eu-central1/securityGroups/sg-1"
	step := func(parent string, refused string) resource.TestStep {
		return resource.TestStep{
			Config: fmt.Sprintf(`
provider "origincloud" {
  endpoint = %q
}

resource "origincloud_network_security_group_rule" "ssh" {
  project        = "p-1"
  region         = "eu-central1"
  security_group = %q
  direction      = "INGRESS"
  protocol       = "TCP"
  first_port     = 22
  cidr_block     = "10.0.0.0/8"
}
`, fake.URL, parent),
			PlanOnly:    true,
			ExpectError: regexp.MustCompile(refused),
		}
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{
			// The bare id, and the relative name, which `.name` is.
			step("sg-1", `(?s)Not a full resource name.*use the .id. of the security\s+group`),
			step(group, `(?s)Not a full resource name.*use the .id. of the security\s+group`),
			// A resource of another service, or another type.
			step(full("compute", "projects/p-1/zones/eu-central1-az1/instances/i-1"), `Not the full name of a security\s+group`),
			step(full("network", "projects/p-1/regions/eu-central1/vpcs/vpc-1"), `Not the full name of a security\s+group`),
			// Another place than the one the rule says it is in.
			step(full("network", "projects/p-2/regions/eu-central1/securityGroups/sg-1"), `the security group is in project "p-2", but\s+project is "p-1"`),
			step(full("network", "projects/p-1/regions/eu-west1/securityGroups/sg-1"), `the security group is in region "eu-west1", but\s+region is "eu-central1"`),
		},
	})
}

func TestASecurityGroupRuleHasExactlyOnePeer(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeNetwork(t)
	fromGroup := `peer_security_group = origincloud_network_security_group.lb.id`
	fromRange := `cidr_block = "10.0.0.0/8"`
	exactlyOne := regexp.MustCompile(`exactly one of this and peer_security_group,\s+same_group\s+must be set`)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{
			// The peers left out read back null, and plan no change.
			{
				Config: peersConfig(fake, fromGroup, ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair("origincloud_network_security_group_rule.from_lb", "peer_security_group", "origincloud_network_security_group.lb", "id"),
					resource.TestCheckNoResourceAttr("origincloud_network_security_group_rule.from_lb", "cidr_block"),
					resource.TestCheckNoResourceAttr("origincloud_network_security_group_rule.from_lb", "same_group"),
					resource.TestCheckResourceAttr("origincloud_network_security_group_rule.from_lb", "description", ""),
					resource.TestCheckResourceAttr("origincloud_network_security_group_rule.within", "same_group", "true"),
					resource.TestCheckNoResourceAttr("origincloud_network_security_group_rule.within", "cidr_block"),
					resource.TestCheckNoResourceAttr("origincloud_network_security_group_rule.within", "peer_security_group"),
				),
			},
			// The peers are a oneof: two of them are refused at the plan,
			// naming the others, and so is none, as the members are
			// REQUIRED.
			{
				Config:      peersConfig(fake, fromGroup, extraSecurityGroupRule(fromGroup+"\n  "+fromRange)),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`(?s)Conflicting oneof members.*at most one of this and cidr_block, same_group\s+may be set`),
			},
			{
				Config:      peersConfig(fake, fromGroup, extraSecurityGroupRule("")),
				ExpectError: exactlyOne,
			},
			{
				Config:      peersConfig(fake, fromGroup, extraSecurityGroupRule(`peer_security_group = origincloud_network_security_group.web.id`)),
				ExpectError: regexp.MustCompile(`peer_security_group is the rule's own group:\s+set same_group`),
			},
			// Switching to another peer replaces the rule, and the new one
			// is created with that peer alone.
			{
				Config: peersConfig(fake, fromRange, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("origincloud_network_security_group_rule.from_lb", plancheck.ResourceActionDestroyBeforeCreate),
					plancheck.ExpectResourceAction("origincloud_network_security_group_rule.within", plancheck.ResourceActionNoop),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("origincloud_network_security_group_rule.from_lb", "cidr_block", "10.0.0.0/8"),
					resource.TestCheckNoResourceAttr("origincloud_network_security_group_rule.from_lb", "peer_security_group"),
				),
			},
			{
				Config: peersConfig(fake, `same_group = true`, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("origincloud_network_security_group_rule.from_lb", plancheck.ResourceActionDestroyBeforeCreate),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("origincloud_network_security_group_rule.from_lb", "same_group", "true"),
					resource.TestCheckNoResourceAttr("origincloud_network_security_group_rule.from_lb", "cidr_block"),
				),
			},
			// Back to the other group, which is deleted after the rule
			// referring to it.
			{
				Config: peersConfig(fake, fromGroup, ""),
				Check:  resource.TestCheckResourceAttrPair("origincloud_network_security_group_rule.from_lb", "peer_security_group", "origincloud_network_security_group.lb", "id"),
			},
		},
		CheckDestroy: checkNetworkDestroyed(fake),
	})
}

// floatingIPConfig returns a configuration of the provider calling fake,
// with a VPC, a subnet, a network interface whose body is iface, and a
// floating IP, associated with the interface unless associated is false.
func floatingIPConfig(fake *fakeNetwork, iface string, associated bool) string {
	config := networkProvider(fake) + fmt.Sprintf(`
resource "origincloud_network_network_interface" "web" {
  project = local.project
  zone    = local.zone
  subnet  = origincloud_network_subnet.web.id
  %s
}

resource "origincloud_network_floating_ip" "web" {
  project = local.project
  zone    = local.zone
  tags    = { "origin:name" = "web" }
}
`, iface)
	if associated {
		config += `
resource "origincloud_network_floating_ip_association" "web" {
  project           = local.project
  zone              = local.zone
  floating_ip       = origincloud_network_floating_ip.web.id
  network_interface = origincloud_network_network_interface.web.id
}
`
	}
	return config
}

func TestAFloatingIPIsAssociatedWithANetworkInterface(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeNetwork(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{
			{
				Config: floatingIPConfig(fake, "", true),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestMatchResourceAttr("origincloud_network_floating_ip.web", "address", regexp.MustCompile(`^203\.0\.113\.[0-9]+$`)),
					resource.TestCheckResourceAttr("origincloud_network_floating_ip.web", "network_interface", ""),
					resource.TestCheckResourceAttr("origincloud_network_network_interface.web", "ipv4_address", "172.16.0.4"),
					resource.TestCheckResourceAttr("origincloud_network_network_interface.web", "state", "AVAILABLE"),
					// Left out, the API chooses it.
					resource.TestCheckResourceAttr("origincloud_network_network_interface.web", "source_address_check", "true"),
					resource.TestCheckResourceAttrPair("origincloud_network_floating_ip_association.web", "private_address", "origincloud_network_network_interface.web", "ipv4_address"),
					resource.TestCheckResourceAttrPair("origincloud_network_floating_ip_association.web", "network_interface", "origincloud_network_network_interface.web", "id"),
					checkNetworkAssociationName("origincloud_network_floating_ip_association.web", "origincloud_network_floating_ip.web", "associations", "origincloud_network_network_interface.web"),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("origincloud_network_network_interface.web", tfjsonpath.New("security_groups"), knownvalue.SetSizeExact(0)),
				},
			},
			// The floating IP reads what its association set at the next
			// refresh.
			{
				RefreshState: true,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair("origincloud_network_floating_ip.web", "network_interface", "origincloud_network_network_interface.web", "id"),
					resource.TestCheckResourceAttr("origincloud_network_floating_ip.web", "private_address", "172.16.0.4"),
					resource.TestCheckResourceAttr("origincloud_network_subnet.web", "available_ipv4_address_count", "4090"),
				),
			},
			{
				ResourceName:      "origincloud_network_floating_ip_association.web",
				ImportState:       true,
				ImportStateVerify: true,
			},
			// Removing the association leaves the address and the interface,
			// which is updated in place.
			{
				Config: floatingIPConfig(fake, "source_address_check = false", false),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("origincloud_network_floating_ip_association.web", plancheck.ResourceActionDestroy),
					plancheck.ExpectResourceAction("origincloud_network_network_interface.web", plancheck.ResourceActionUpdate),
					plancheck.ExpectResourceAction("origincloud_network_floating_ip.web", plancheck.ResourceActionNoop),
				}},
				Check: resource.TestCheckResourceAttr("origincloud_network_network_interface.web", "source_address_check", "false"),
			},
			{
				RefreshState: true,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("origincloud_network_floating_ip.web", "network_interface", ""),
					resource.TestCheckResourceAttr("origincloud_network_floating_ip.web", "private_address", ""),
				),
			},
			// Associated again, then destroyed: the association before the
			// interface it refers to.
			{Config: floatingIPConfig(fake, "source_address_check = false", true)},
		},
		CheckDestroy: checkNetworkDestroyed(fake),
	})
}

func TestNetworkListDataSourcesReadEveryPage(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeNetwork(t)
	resources := networkProvider(fake) + `
resource "origincloud_network_security_group" "web" {
  project = local.project
  region  = local.region
  vpc     = origincloud_network_vpc.main.id
}

resource "origincloud_network_security_group_rule" "https" {
  project        = local.project
  region         = local.region
  security_group = origincloud_network_security_group.web.id
  direction      = "INGRESS"
  protocol       = "TCP"
  first_port     = 443
  cidr_block     = "0.0.0.0/0"
}

# Each created after the one before, so listed after it.
resource "origincloud_network_security_group_rule" "ephemeral" {
  project        = local.project
  region         = local.region
  security_group = origincloud_network_security_group.web.id
  direction      = "EGRESS"
  protocol       = "UDP"
  first_port     = 32768
  last_port      = 60999
  cidr_block     = "::/0"
  depends_on     = [origincloud_network_security_group_rule.https]
}

resource "origincloud_network_security_group_rule" "within" {
  project        = local.project
  region         = local.region
  security_group = origincloud_network_security_group.web.id
  direction      = "INGRESS"
  protocol       = "ALL"
  same_group     = true
  depends_on     = [origincloud_network_security_group_rule.ephemeral]
}
`
	lists := resources + `
data "origincloud_network_security_group_rules" "web" {
  project        = local.project
  region         = local.region
  security_group = origincloud_network_security_group.web.id
}

data "origincloud_network_vpcs" "central" {
  project = local.project
  region  = local.region
}

data "origincloud_network_subnets" "az1" {
  project = local.project
  zone    = local.zone
}

data "origincloud_network_subnets" "az2" {
  project = local.project
  zone    = "eu-central1-az2"
}
`

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{
			{Config: resources},
			// The fake answers one resource per page: every one is read.
			{
				Config: lists,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("data.origincloud_network_security_group_rules.web", "security_group_rules.#", "3"),
					resource.TestCheckResourceAttrPair("data.origincloud_network_security_group_rules.web", "security_group_rules.0.name", "origincloud_network_security_group_rule.https", "name"),
					resource.TestCheckResourceAttrPair("data.origincloud_network_security_group_rules.web", "security_group_rules.1.name", "origincloud_network_security_group_rule.ephemeral", "name"),
					resource.TestCheckResourceAttrPair("data.origincloud_network_security_group_rules.web", "security_group_rules.2.name", "origincloud_network_security_group_rule.within", "name"),
					resource.TestCheckResourceAttr("data.origincloud_network_security_group_rules.web", "security_group_rules.1.direction", "EGRESS"),
					resource.TestCheckResourceAttr("data.origincloud_network_security_group_rules.web", "security_group_rules.1.last_port", "60999"),
					resource.TestCheckResourceAttr("data.origincloud_network_security_group_rules.web", "security_group_rules.2.same_group", "true"),
					resource.TestCheckResourceAttr("data.origincloud_network_vpcs.central", "vpcs.#", "1"),
					resource.TestCheckResourceAttr("data.origincloud_network_vpcs.central", "vpcs.0.tags.env", "test"),
					resource.TestCheckResourceAttr("data.origincloud_network_subnets.az1", "subnets.#", "1"),
					resource.TestCheckResourceAttrPair("data.origincloud_network_subnets.az1", "subnets.0.vpc", "origincloud_network_vpc.main", "id"),
				),
				// A zone without subnets lists none: an empty list, not null.
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("data.origincloud_network_subnets.az2", tfjsonpath.New("subnets"), knownvalue.ListSizeExact(0)),
				},
			},
		},
		CheckDestroy: checkNetworkDestroyed(fake),
	})
}

func TestARegionalProviderCallsNetworkAtItsRegionsHost(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	t.Setenv("ORIGINCLOUD_REGION", "")
	fake := newFakeNetwork(t)
	// Operations are waited on: their names, in a zone, reach the
	// region's host too.
	fake.pending = true
	const host = "network.eu-central1.origincloudapis.eu"
	h := &hosts{servers: map[string]*httptest.Server{host: fake.Server}}
	regional := map[string]func() (tfprotov6.ProviderServer, error){
		"origincloud": providerserver.NewProtocol6WithError(&originCloud{version: "test", httpClient: &http.Client{Transport: h}}),
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: regional,
		Steps: []resource.TestStep{
			{
				Config: strings.Replace(networkProvider(fake), fmt.Sprintf("endpoint = %q", fake.URL), `region = "eu-central1"`, 1) + `
data "origincloud_network_vpcs" "central" {
  project    = local.project
  region     = local.region
  depends_on = [origincloud_network_subnet.web]
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair("origincloud_network_subnet.web", "vpc", "origincloud_network_vpc.main", "id"),
					resource.TestCheckResourceAttr("data.origincloud_network_vpcs.central", "vpcs.#", "1"),
					func(*terraform.State) error {
						calls := h.calls()
						for _, want := range []string{
							host + " /v1beta1/" + networkRegion + "/vpcs",
							host + " /v1beta1/" + networkZone + "/subnets",
						} {
							if !slices.Contains(calls, want) {
								return fmt.Errorf("no call %q in %v", want, calls)
							}
						}
						waits := regexp.MustCompile("^" + regexp.QuoteMeta(host+" /v1beta1/"+networkZone) + "/operations/op-[0-9]+:wait$")
						if !slices.ContainsFunc(calls, waits.MatchString) {
							return fmt.Errorf("no operation waited on in %v", calls)
						}
						for _, call := range calls {
							if !strings.HasPrefix(call, host+" ") {
								return fmt.Errorf("a call went to another host: %q", call)
							}
						}
						return nil
					},
				),
			},
		},
	})
}

// targetGroupConfig returns a target group in the network provider's VPC
// that selects the instances carrying selector, and the data sources that
// read its targets. The data sources wait for the group, whose targets its
// selector changes.
func targetGroupConfig(fake *fakeNetwork, selector string) string {
	return networkProvider(fake) + fmt.Sprintf(`
resource "origincloud_network_target_group" "web" {
  project         = local.project
  region          = local.region
  vpc             = origincloud_network_vpc.main.id
  protocol        = "TCP"
  port            = 8080
  target_selector = %s
}

data "origincloud_network_targets" "web" {
  project      = local.project
  region       = local.region
  target_group = origincloud_network_target_group.web.id
  depends_on   = [origincloud_network_target_group.web]
}
`, selector)
}

func TestATargetGroupSelectsItsTargetsByInstanceTags(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeNetwork(t)
	const group = "origincloud_network_target_group.web"
	const targets = "data.origincloud_network_targets.web"
	// The instances are set once the group's VPC exists.
	setInstances := func() {
		vpc := ""
		fake.mu.Lock()
		for name := range fake.resources {
			if strings.Contains(name, "/vpcs/") {
				vpc = name
			}
		}
		fake.mu.Unlock()
		const zone = "projects/p-1/zones/eu-central1-az1"
		fake.setInstance(zone+"/instances/web-1", map[string]string{"role": "web", "env": "prod"}, vpc, zone+"/networkInterfaces/eni-91")
		fake.setInstance(zone+"/instances/web-2", map[string]string{"role": "web", "env": "dev"}, vpc, zone+"/networkInterfaces/eni-92")
		fake.setInstance(zone+"/instances/db-1", map[string]string{"role": "db", "env": "prod"}, vpc, zone+"/networkInterfaces/eni-93")
		// In the project's VPC of no group of this test.
		fake.setInstance(zone+"/instances/web-3", map[string]string{"role": "web", "env": "prod"}, "projects/p-1/regions/eu-central1/vpcs/other", zone+"/networkInterfaces/eni-94")
	}
	update := func(action plancheck.ResourceActionType) resource.ConfigPlanChecks {
		return resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(group, action)}}
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{
			// No instance carries the tag yet: the group has no target.
			{
				Config: targetGroupConfig(fake, `{ role = "web" }`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(group, "target_selector.%", "1"),
					resource.TestCheckResourceAttr(group, "target_selector.role", "web"),
					resource.TestCheckResourceAttr(targets, "targets.#", "0"),
				),
			},
			// The selector is updated in place, and the targets are the
			// instances that match all of it, in the group's VPC.
			{
				PreConfig:        setInstances,
				Config:           targetGroupConfig(fake, `{ role = "web", env = "prod" }`),
				ConfigPlanChecks: update(plancheck.ResourceActionUpdate),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(group, "target_selector.%", "2"),
					resource.TestCheckResourceAttr(targets, "targets.#", "1"),
					resource.TestCheckResourceAttr(targets, "targets.0.instance", "//compute.origincloudapis.eu/projects/p-1/zones/eu-central1-az1/instances/web-1"),
					resource.TestCheckResourceAttr(targets, "targets.0.network_interface", "//network.origincloudapis.eu/projects/p-1/zones/eu-central1-az1/networkInterfaces/eni-91"),
					resource.TestCheckResourceAttr(targets, "targets.0.health.state", "HEALTHY"),
					resource.TestCheckResourceAttr(targets, "targets.0.create_time", networkCreateTime.Format(time.RFC3339)),
					resource.TestMatchResourceAttr(targets, "targets.0.name", regexp.MustCompile(`^projects/p-1/regions/eu-central1/targetGroups/tg-[0-9]+/targets/eni-91$`)),
				),
			},
			// A wider selector adds the other instance; the first stays.
			{
				Config:           targetGroupConfig(fake, `{ role = "web" }`),
				ConfigPlanChecks: update(plancheck.ResourceActionUpdate),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(targets, "targets.#", "2"),
					resource.TestCheckResourceAttr(targets, "targets.0.instance", "//compute.origincloudapis.eu/projects/p-1/zones/eu-central1-az1/instances/web-1"),
					resource.TestCheckResourceAttr(targets, "targets.1.instance", "//compute.origincloudapis.eu/projects/p-1/zones/eu-central1-az1/instances/web-2"),
				),
			},
			// A selector of no pair is refused by the API.
			{
				Config:      targetGroupConfig(fake, `{}`),
				ExpectError: regexp.MustCompile(`target_selector`),
			},
			// The target is read by its name too.
			{
				Config: targetGroupConfig(fake, `{ role = "web" }`) + `
data "origincloud_network_target" "first" {
  name = data.origincloud_network_targets.web.targets[0].name
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair("data.origincloud_network_target.first", "instance", targets, "targets.0.instance"),
					resource.TestCheckResourceAttrPair("data.origincloud_network_target.first", "network_interface", targets, "targets.0.network_interface"),
					resource.TestCheckResourceAttr("data.origincloud_network_target.first", "health.state", "HEALTHY"),
				),
			},
		},
		CheckDestroy: checkNetworkDestroyed(fake),
	})
}

func TestATargetCantBeCreatedChangedOrDeleted(t *testing.T) {
	fake := newFakeNetwork(t)
	for _, method := range []string{http.MethodPost, http.MethodPatch, http.MethodDelete} {
		req, _ := http.NewRequest(method, fake.URL+"/v1beta1/projects/p-1/regions/eu-central1/targetGroups/tg-1/targets/eni-1", nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s answered %d, not 404", method, resp.StatusCode)
		}
	}
}
