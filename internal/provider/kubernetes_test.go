package provider

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const (
	kubernetesCluster  = "origincloud_kubernetes_cluster.prod"
	kubernetesNodePool = "origincloud_kubernetes_node_pool.web"
)

// kubernetesConfig returns a configuration of the provider calling fake,
// with a cluster whose body is cluster, a node pool in it whose body is
// pool, and more after them.
func kubernetesConfig(fake *fakeKubernetes, cluster, pool, more string) string {
	return fmt.Sprintf(`
provider "origincloud" {
  endpoint = %q
}

resource "origincloud_kubernetes_cluster" "prod" {
  project = "p-1"
  region  = "eu-central1"
  %s
}

resource "origincloud_kubernetes_node_pool" "web" {
  project       = "p-1"
  region        = "eu-central1"
  cluster       = origincloud_kubernetes_cluster.prod.id
  zone          = "//location.origincloudapis.eu/zones/eu-central1-az1"
  instance_type = "//compute.origincloudapis.eu/instanceTypes/gp1.core.2"
  subnet        = "//network.origincloudapis.eu/projects/p-1/zones/eu-central1-az1/subnets/sn-1"
  %s
}
`, fake.URL, cluster, pool) + more
}

// expectMutations checks that the mutations fake received since the
// first skip of them are want.
func expectMutations(fake *fakeKubernetes, skip *int, want ...string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		got := fake.mutations()[*skip:]
		*skip += len(got)
		if !slices.Equal(got, want) {
			return fmt.Errorf("the mutations were\n%s\nnot\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
		return nil
	}
}

// A cluster and a node pool are created, each waiting on its operation,
// which the API names in the region; changed in place where the API
// allows it; listed; imported; replaced when the version changes; and
// destroyed, the node pool first.
func TestAKubernetesClusterAndItsNodePoolAreCreatedChangedListedImportedAndDestroyed(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeKubernetes(t)
	seen := 0
	const (
		cluster1 = kubernetesRegion + "/clusters/cls-1"
		pool1    = cluster1 + "/nodePools/np-3"
	)
	created := kubernetesConfig(fake,
		`kubernetes_version = "1.31"
  tags               = { team = "web" }`,
		`node_count = 3
  node_taints = [{ key = "dedicated", value = "web", effect = "NO_SCHEDULE" }]`, "")
	changed := kubernetesConfig(fake,
		`kubernetes_version  = "1.31"
  tags                = { team = "platform" }
  endpoint_allow_list = ["203.0.113.0/24"]`,
		`node_count  = 5
  node_labels = { workload = "web" }
  node_taints = [{ key = "dedicated", value = "web", effect = "NO_SCHEDULE" }]`, "")

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{
			{
				Config: created,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(kubernetesCluster, "name", cluster1),
					checkFullName(kubernetesCluster),
					resource.TestCheckResourceAttr(kubernetesCluster, "state", "RUNNING"),
					resource.TestCheckResourceAttr(kubernetesCluster, "endpoint", "https://cls-1.k8s.eu-central1.origincloud.zone:6443"),
					resource.TestMatchResourceAttr(kubernetesCluster, "certificate_authority", regexp.MustCompile(`^-----BEGIN CERTIFICATE-----`)),
					resource.TestCheckResourceAttr(kubernetesCluster, "creator", "//iam.origincloudapis.eu/users/u-me"),
					resource.TestCheckResourceAttr(kubernetesCluster, "create_time", "2026-11-01T12:00:00Z"),
					resource.TestCheckResourceAttr(kubernetesCluster, "tags.team", "web"),
					resource.TestCheckResourceAttr(kubernetesNodePool, "name", pool1),
					checkFullName(kubernetesNodePool),
					resource.TestCheckResourceAttr(kubernetesNodePool, "cluster", "//kubernetes.origincloudapis.eu/"+cluster1),
					resource.TestCheckResourceAttr(kubernetesNodePool, "state", "RUNNING"),
					resource.TestCheckResourceAttr(kubernetesNodePool, "node_count", "3"),
					// Left out, the API's size.
					resource.TestCheckResourceAttr(kubernetesNodePool, "boot_volume_size_gib", "30"),
					resource.TestCheckResourceAttr(kubernetesNodePool, "node_taints.0.effect", "NO_SCHEDULE"),
					expectMutations(fake, &seen,
						"POST "+kubernetesRegion+"/clusters",
						"POST "+kubernetesRegion+"/operations/op-2:wait",
						"POST "+cluster1+"/nodePools",
						"POST "+kubernetesRegion+"/operations/op-4:wait",
					),
				),
			},
			// Tags and the endpoint's allow list change a cluster in place,
			// and the node count and labels a node pool, waiting on its
			// operation.
			{
				Config: changed,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(kubernetesCluster, plancheck.ResourceActionUpdate),
					plancheck.ExpectResourceAction(kubernetesNodePool, plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(kubernetesCluster, "tags.team", "platform"),
					resource.TestCheckResourceAttr(kubernetesCluster, "endpoint_allow_list.0", "203.0.113.0/24"),
					resource.TestCheckResourceAttr(kubernetesNodePool, "node_count", "5"),
					resource.TestCheckResourceAttr(kubernetesNodePool, "node_labels.workload", "web"),
					resource.TestCheckResourceAttr(kubernetesNodePool, "name", pool1),
					expectMutations(fake, &seen,
						"PATCH "+cluster1+" tags,endpointAllowList",
						"PATCH "+pool1+" nodeCount,nodeLabels",
						"POST "+kubernetesRegion+"/operations/op-5:wait",
					),
				),
			},
			// Listed, by region and by cluster.
			{
				Config: changed + `
data "origincloud_kubernetes_clusters" "p1" {
  project = "p-1"
  region  = "eu-central1"
}

data "origincloud_kubernetes_node_pools" "prod" {
  project = "p-1"
  region  = "eu-central1"
  cluster = origincloud_kubernetes_cluster.prod.id
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("data.origincloud_kubernetes_clusters.p1", "clusters.#", "1"),
					resource.TestCheckResourceAttrPair("data.origincloud_kubernetes_clusters.p1", "clusters.0.id", kubernetesCluster, "id"),
					resource.TestCheckResourceAttr("data.origincloud_kubernetes_clusters.p1", "clusters.0.endpoint", "https://cls-1.k8s.eu-central1.origincloud.zone:6443"),
					resource.TestCheckResourceAttr("data.origincloud_kubernetes_node_pools.prod", "node_pools.#", "1"),
					resource.TestCheckResourceAttrPair("data.origincloud_kubernetes_node_pools.prod", "node_pools.0.id", kubernetesNodePool, "id"),
					resource.TestCheckResourceAttr("data.origincloud_kubernetes_node_pools.prod", "node_pools.0.node_count", "5"),
					expectMutations(fake, &seen),
				),
			},
			// Imported, as they are: the cluster by its id, its full name,
			// the node pool by its relative name.
			{
				Config:            changed,
				ResourceName:      kubernetesCluster,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config:            changed,
				ResourceName:      kubernetesNodePool,
				ImportState:       true,
				ImportStateId:     pool1,
				ImportStateVerify: true,
			},
			// The next version upgrades the cluster in place, which the apply
			// waits for; the node pool keeps its version.
			{
				Config: strings.Replace(changed, `"1.31"`, `"1.32"`, 1),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(kubernetesCluster, plancheck.ResourceActionUpdate),
					plancheck.ExpectResourceAction(kubernetesNodePool, plancheck.ResourceActionNoop),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(kubernetesCluster, "kubernetes_version", "1.32"),
					resource.TestCheckResourceAttr(kubernetesCluster, "name", cluster1),
					resource.TestCheckResourceAttr(kubernetesCluster, "state", "RUNNING"),
					resource.TestCheckResourceAttr(kubernetesCluster, "state_reason", ""),
					expectMutations(fake, &seen, "PATCH "+cluster1+" kubernetesVersion"),
				),
			},
		},
		CheckDestroy: func(*terraform.State) error {
			if clusters, pools := fake.count(); clusters != 0 || pools != 0 {
				return fmt.Errorf("%d clusters and %d node pools are left", clusters, pools)
			}
			return nil
		},
	})
}

// A version the region doesn't support is refused by the API, whose error
// the apply reports, and leaves nothing behind.
func TestAKubernetesClusterOfAVersionTheRegionDoesntSupportIsRefused(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeKubernetes(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{
			{
				Config:      kubernetesConfig(fake, `kubernetes_version = "1.20"`, `node_count = 1`, ""),
				ExpectError: regexp.MustCompile(`BAD_REQUEST: kubernetes_version 1\.20 isn't one the region\s+supports`),
			},
		},
		CheckDestroy: func(*terraform.State) error {
			if clusters, pools := fake.count(); clusters != 0 || pools != 0 {
				return fmt.Errorf("%d clusters and %d node pools are left", clusters, pools)
			}
			return nil
		},
	})
}

// An upgrade the API refuses fails the apply with its message, and the
// state keeps the version the cluster has.
func TestARefusedKubernetesUpgradeKeepsTheVersion(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeKubernetes(t)
	config := func(version string) string {
		return kubernetesConfig(fake, `kubernetes_version = "`+version+`"`, `node_count = 1`, "")
	}
	unchanged := func(version string) resource.TestStep {
		return resource.TestStep{
			Config: config(version),
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectEmptyPlan(),
			}},
			Check: resource.TestCheckResourceAttr(kubernetesCluster, "kubernetes_version", version),
		}
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{
			{Config: config("1.31")},
			// A skipped minor version.
			{
				Config:      config("1.33"),
				ExpectError: regexp.MustCompile(`FAILED_PRECONDITION: only the next minor version`),
			},
			unchanged("1.31"),
			{Config: config("1.32")},
			// The node pool still runs 1.31.
			{
				Config:      config("1.33"),
				ExpectError: regexp.MustCompile(`runs\s+an\s+older\s+version`),
			},
			unchanged("1.32"),
		},
	})
}

// An upgrade that ends FAILED fails the apply with the cluster's reason.
func TestAKubernetesUpgradeThatFailsReportsTheReason(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeKubernetes(t)
	fake.upgradeFails = true

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{
			{Config: kubernetesConfig(fake, `kubernetes_version = "1.31"`, `node_count = 1`, "")},
			{
				Config:      kubernetesConfig(fake, `kubernetes_version = "1.32"`, `node_count = 1`, ""),
				ExpectError: regexp.MustCompile(`It\s+is\s+FAILED,\s+not\s+RUNNING:\s+the\s+control\s+plane\s+didn't\s+start`),
			},
		},
	})
}

// A node pool's version is changed in place, not by replacing the pool: it
// is sent in the mask and waited for on its operation. A cluster and its
// node pool upgraded in one apply are upgraded in that order.
func TestAKubernetesNodePoolIsUpgradedInPlaceAfterItsCluster(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeKubernetes(t)
	seen := 0
	const (
		cluster1 = kubernetesRegion + "/clusters/cls-1"
		pool1    = cluster1 + "/nodePools/np-3"
	)
	config := func(version string) string {
		return kubernetesConfig(fake, `kubernetes_version = "`+version+`"`, `node_count = 1
  kubernetes_version = "`+version+`"`, "")
	}
	// The pool's version follows the cluster's, so both change at once.
	both := strings.NewReplacer(`kubernetes_version = "1.31"`, `kubernetes_version = "1.32"`).Replace(config("1.31"))

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{
			{
				Config: config("1.31"),
				Check: expectMutations(fake, &seen,
					"POST "+kubernetesRegion+"/clusters",
					"POST "+kubernetesRegion+"/operations/op-2:wait",
					"POST "+cluster1+"/nodePools",
					"POST "+kubernetesRegion+"/operations/op-4:wait",
				),
			},
			{
				Config: both,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(kubernetesCluster, plancheck.ResourceActionUpdate),
					plancheck.ExpectResourceAction(kubernetesNodePool, plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(kubernetesCluster, "state", "RUNNING"),
					resource.TestCheckResourceAttr(kubernetesNodePool, "kubernetes_version", "1.32"),
					resource.TestCheckResourceAttr(kubernetesNodePool, "name", pool1),
					resource.TestCheckResourceAttr(kubernetesNodePool, "state", "RUNNING"),
					// The cluster is RUNNING again before the pool is sent.
					expectMutations(fake, &seen,
						"PATCH "+cluster1+" kubernetesVersion",
						"PATCH "+pool1+" kubernetesVersion",
						"POST "+kubernetesRegion+"/operations/op-5:wait",
					),
				),
			},
		},
	})
}

// A node pool's upgrade the API refuses fails the apply with its message,
// and the state keeps the version the pool has.
func TestARefusedKubernetesNodePoolUpgradeKeepsTheVersion(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeKubernetes(t)
	config := func(cluster, pool string) string {
		return kubernetesConfig(fake, `kubernetes_version = "`+cluster+`"`, `node_count = 1
  kubernetes_version = "`+pool+`"`, "")
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{
			{Config: config("1.32", "1.31")},
			// A skipped minor version.
			{
				Config:      config("1.32", "1.33"),
				ExpectError: regexp.MustCompile(`FAILED_PRECONDITION: only the next minor version`),
			},
		},
	})
}

// An upgrade that pauses fails the apply with the API's message. The API
// answers with the new version from the start, so a later plan doesn't
// replace the pool, which stays UPDATING.
func TestAPausedKubernetesNodePoolUpgradeDoesntReplaceThePool(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeKubernetes(t)
	config := func(pool string) string {
		return kubernetesConfig(fake, `kubernetes_version = "1.32"`, `node_count = 1
  kubernetes_version = "`+pool+`"`, "")
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{
			{Config: config("1.31")},
			{
				PreConfig:   func() { fake.upgradePauses = true },
				Config:      config("1.32"),
				ExpectError: regexp.MustCompile(`FAILED_PRECONDITION:\s+the\s+upgrade\s+paused:\s+node\s+n-2\s+can't\s+be\s+drained`),
			},
			// Nothing to replace or change: the pool has the new version.
			{
				Config: config("1.32"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(kubernetesNodePool, plancheck.ResourceActionNoop),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(kubernetesNodePool, "kubernetes_version", "1.32"),
					resource.TestCheckResourceAttr(kubernetesNodePool, "state", "UPDATING"),
					resource.TestMatchResourceAttr(kubernetesNodePool, "state_reason", regexp.MustCompile(`node n-2`)),
				),
			},
		},
		// The pool is UPDATING, which the fake lets go.
		CheckDestroy: func(*terraform.State) error { return nil },
	})
}
