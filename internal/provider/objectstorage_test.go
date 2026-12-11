package provider

import (
	"fmt"
	"regexp"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const (
	bucketExports     = "origincloud_objectstorage_bucket.exports"
	bucketExportsName = bucketRegion + "/buckets/exports"
)

// objectStorageConfig returns a configuration of the provider calling fake,
// with the bucket exports whose body is body, or none when body is empty,
// and more after it.
func objectStorageConfig(fake *fakeObjectStorage, body, more string) string {
	config := fmt.Sprintf(`
provider "origincloud" {
  endpoint = %q
}
`, fake.URL)
	if body != "" {
		config += fmt.Sprintf(`
resource "origincloud_objectstorage_bucket" "exports" {
  project   = "p-1"
  region    = "eu-central1"
  bucket_id = "exports"
  %s
}
`, body)
	}
	return config + more
}

func TestBucketsAreCreatedSampledReplacedImportedAndDeleted(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeObjectStorage(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{
			// Created under the name chosen, denied to HMAC keys, and not yet
			// sampled: its usage is unset, not 0.
			{
				Config: objectStorageConfig(fake, `tags = { team = "billing" }`, ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(bucketExports, "name", bucketExportsName),
					checkFullName(bucketExports),
					resource.TestCheckResourceAttr(bucketExports, "bucket_id", "exports"),
					resource.TestCheckResourceAttr(bucketExports, "hmac_key_access", "DENIED"),
					resource.TestCheckResourceAttr(bucketExports, "blocked", "false"),
					resource.TestCheckResourceAttr(bucketExports, "create_time", "2026-11-01T12:00:00Z"),
					resource.TestCheckResourceAttr(bucketExports, "tags.team", "billing"),
					resource.TestCheckNoResourceAttr(bucketExports, "block_time"),
					resource.TestCheckNoResourceAttr(bucketExports, "stored_bytes"),
					resource.TestCheckNoResourceAttr(bucketExports, "object_count"),
					resource.TestCheckNoResourceAttr(bucketExports, "usage_update_time"),
				),
			},
			// Once sampled, the refresh reads the usage, and nothing is
			// planned for it: an empty bucket says 0.
			{
				PreConfig: func() { fake.sample(bucketExportsName, 0, 0) },
				Config:    objectStorageConfig(fake, `tags = { team = "billing" }`, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectEmptyPlan(),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(bucketExports, "stored_bytes", "0"),
					resource.TestCheckResourceAttr(bucketExports, "object_count", "0"),
					resource.TestCheckResourceAttr(bucketExports, "usage_update_time", "2026-11-01T12:05:00Z"),
				),
			},
			// The API has no update: new tags replace the bucket, under the
			// same name, which its delete frees in its own project at once.
			{
				Config: objectStorageConfig(fake, `tags = { team = "payments" }`, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(bucketExports, plancheck.ResourceActionReplace),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(bucketExports, "tags.team", "payments"),
					resource.TestCheckNoResourceAttr(bucketExports, "stored_bytes"),
				),
			},
			// Adopted by name.
			{
				Config:            objectStorageConfig(fake, `tags = { team = "payments" }`, ""),
				ResourceName:      bucketExports,
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
		CheckDestroy: func(*terraform.State) error {
			if fake.has(bucketExportsName) {
				return fmt.Errorf("%s is left after the destroy", bucketExportsName)
			}
			want := []string{
				"POST " + bucketRegion + "/buckets?bucketId=exports",
				// The replacement: deleted, created again.
				"DELETE " + bucketExportsName,
				"POST " + bucketRegion + "/buckets?bucketId=exports",
				// The destroy.
				"DELETE " + bucketExportsName,
			}
			if got := fake.mutations(); !slices.Equal(got, want) {
				return fmt.Errorf("the mutations were %v, not %v", got, want)
			}
			return nil
		},
	})
}

func TestABucketThatHoldsObjectsIsntDestroyed(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeObjectStorage(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{
			{
				Config: objectStorageConfig(fake, `tags = { team = "billing" }`, ""),
			},
			// The API's refusal reaches the user, and the bucket stays in the
			// state and in the API.
			{
				PreConfig:   func() { fake.sample(bucketExportsName, 1048576, 3) },
				Config:      objectStorageConfig(fake, "", ""),
				ExpectError: regexp.MustCompile(`FAILED_PRECONDITION:\s+projects/p-1/regions/eu-central1/buckets/exports\s+isn't\s+empty`),
			},
			// Emptied, it is destroyed.
			{
				PreConfig: func() { fake.sample(bucketExportsName, 0, 0) },
				Config:    objectStorageConfig(fake, "", ""),
				Check: func(*terraform.State) error {
					if fake.has(bucketExportsName) {
						return fmt.Errorf("%s is left after the destroy", bucketExportsName)
					}
					return nil
				},
			},
		},
	})
}

func TestATakenBucketNameIsRefused(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeObjectStorage(t)
	fake.seedBucket("exports", nil)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{{
			Config:      objectStorageConfig(fake, `tags = { team = "billing" }`, ""),
			ExpectError: regexp.MustCompile(`CONFLICT: the name exports is taken in the region`),
		}},
	})
}

func TestBucketsAreListedWithTheirUsage(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeObjectStorage(t)
	sampled := fake.seedBucket("logs", map[string]string{"team": "ops"})
	fake.sample(sampled, 1048576, 3)
	fake.seedBucket("temp", nil)
	const list = "data.origincloud_objectstorage_buckets.all"

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{{
			Config: objectStorageConfig(fake, "", `
data "origincloud_objectstorage_buckets" "all" {
  project = "p-1"
  region  = "eu-central1"
}
`),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(list, "buckets.#", "2"),
				resource.TestCheckResourceAttr(list, "buckets.0.name", sampled),
				resource.TestCheckResourceAttr(list, "buckets.0.id", "//objectstorage.origincloudapis.eu/"+sampled),
				resource.TestCheckResourceAttr(list, "buckets.0.tags.team", "ops"),
				resource.TestCheckResourceAttr(list, "buckets.0.stored_bytes", "1048576"),
				resource.TestCheckResourceAttr(list, "buckets.0.object_count", "3"),
				resource.TestCheckResourceAttr(list, "buckets.0.hmac_key_access", "DENIED"),
				resource.TestCheckResourceAttr(list, "buckets.1.name", bucketRegion+"/buckets/temp"),
				resource.TestCheckNoResourceAttr(list, "buckets.1.stored_bytes"),
				resource.TestCheckNoResourceAttr(list, "buckets.1.object_count"),
				resource.TestCheckNoResourceAttr(list, "buckets.1.usage_update_time"),
			),
		}},
	})
}
