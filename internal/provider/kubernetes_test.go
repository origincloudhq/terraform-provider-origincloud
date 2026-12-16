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
			// Another version replaces the cluster, and so the node pool in
			// it, which is destroyed first.
			{
				Config: strings.Replace(changed, `"1.31"`, `"1.32"`, 1),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(kubernetesCluster, plancheck.ResourceActionReplace),
					plancheck.ExpectResourceAction(kubernetesNodePool, plancheck.ResourceActionReplace),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(kubernetesCluster, "kubernetes_version", "1.32"),
					resource.TestCheckResourceAttr(kubernetesCluster, "name", kubernetesRegion+"/clusters/cls-8"),
					resource.TestCheckResourceAttr(kubernetesNodePool, "cluster", "//kubernetes.origincloudapis.eu/"+kubernetesRegion+"/clusters/cls-8"),
					expectMutations(fake, &seen,
						"DELETE "+pool1,
						"POST "+kubernetesRegion+"/operations/op-6:wait",
						"DELETE "+cluster1,
						"POST "+kubernetesRegion+"/operations/op-7:wait",
						"POST "+kubernetesRegion+"/clusters",
						"POST "+kubernetesRegion+"/operations/op-9:wait",
						"POST "+kubernetesRegion+"/clusters/cls-8/nodePools",
						"POST "+kubernetesRegion+"/operations/op-11:wait",
					),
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
