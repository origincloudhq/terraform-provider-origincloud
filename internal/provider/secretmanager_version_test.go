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
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	secretmanagerv1beta1 "go.origincloud.eu/sdk/secretmanager/v1beta1"
)

const (
	secretVersion = "origincloud_secret_manager_secret_version.v"
	// versionN is the name of the version n of secretDBName.
	versionPrefix = secretDBName + "/versions/"
)

// secretVersionConfig returns a configuration with the secret billing-db,
// destroyed with force_delete, and its version v with body, or none when body
// is empty, and more after it.
func secretVersionConfig(fake *fakeSecretManager, body, more string) string {
	config := secretManagerConfig(fake, `force_delete = true`, "")
	if body != "" {
		config += fmt.Sprintf(`
resource "origincloud_secret_manager_secret_version" "v" {
  project = "p-1"
  region  = "eu-central1"
  secret  = origincloud_secret_manager_secret.db.id
  %s
}
`, body)
	}
	return config + more
}

// checkPayloadNowhere fails when any attribute of the state, of any resource,
// holds the text, which the state is read as the user's disk has it.
func checkPayloadNowhere(text string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		for _, module := range s.Modules {
			for address, r := range module.Resources {
				for key, value := range r.Primary.Attributes {
					if strings.Contains(value, text) {
						return fmt.Errorf("%s's %s holds the payload", address, key)
					}
				}
			}
		}
		return nil
	}
}

// checkVersions fails unless the secret's versions are the ones in the states,
// by number from 1.
func checkVersions(fake *fakeSecretManager, states ...secretmanagerv1beta1.SecretVersion_State) resource.TestCheckFunc {
	return func(*terraform.State) error {
		var got []secretmanagerv1beta1.SecretVersion_State
		for _, name := range fake.versionNames(secretDBName) {
			got = append(got, fake.versionState(name))
		}
		if !slices.Equal(got, states) {
			return fmt.Errorf("the versions are %v, not %v", got, states)
		}
		return nil
	}
}

func checkPayload(fake *fakeSecretManager, n int, want string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		got, ok := fake.payload(fmt.Sprintf("%s%d", versionPrefix, n))
		if !ok || string(got) != want {
			return fmt.Errorf("version %d holds %q (%t), not %q", n, got, ok, want)
		}
		return nil
	}
}

func TestSecretVersionsAreAddedWithAWriteOnlyPayloadDisabledInPlaceReplacedAndDestroyed(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeSecretManager(t)
	const payload1, payload2 = "hunter2-first", "hunter2-second"

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		Steps: []resource.TestStep{
			// Added with a write-only payload: the API holds it, the state
			// doesn't, nor does the plan.
			{
				Config: secretVersionConfig(fake, fmt.Sprintf(`payload_wo = %q
  payload_wo_version = 1`, payload1), ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretVersion, "name", versionPrefix+"1"),
					checkFullName(secretVersion),
					resource.TestCheckResourceAttr(secretVersion, "version", "1"),
					resource.TestCheckResourceAttr(secretVersion, "secret", "//secretmanager.origincloudapis.eu/"+secretDBName),
					resource.TestCheckResourceAttr(secretVersion, "state", "ENABLED"),
					resource.TestCheckResourceAttr(secretVersion, "enabled", "true"),
					resource.TestCheckResourceAttr(secretVersion, "create_time", "2026-11-03T08:01:00Z"),
					resource.TestCheckNoResourceAttr(secretVersion, "destroy_time"),
					resource.TestCheckNoResourceAttr(secretVersion, "payload"),
					resource.TestCheckNoResourceAttr(secretVersion, "payload_wo"),
					resource.TestCheckResourceAttr(secretVersion, "payload_wo_version", "1"),
					checkPayloadNowhere(payload1),
					checkPayload(fake, 1, payload1),
					func(s *terraform.State) error {
						// The state as Terraform writes it: an explicit read of the
						// attributes' values, with the payload nowhere in it.
						attrs := s.RootModule().Resources[secretVersion].Primary.Attributes
						for key := range attrs {
							if strings.HasPrefix(key, "payload") && key != "payload_wo_version" {
								return fmt.Errorf("the state holds %s", key)
							}
						}
						return nil
					},
				),
			},
			// Disabled in place, by the method that disables, and enabled again.
			{
				Config: secretVersionConfig(fake, fmt.Sprintf(`payload_wo = %q
  payload_wo_version = 1
  enabled = false`, payload1), ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(secretVersion, plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretVersion, "enabled", "false"),
					resource.TestCheckResourceAttr(secretVersion, "state", "DISABLED"),
					resource.TestCheckResourceAttr(secretVersion, "name", versionPrefix+"1"),
					checkVersions(fake, secretmanagerv1beta1.SecretVersion_DISABLED),
				),
			},
			{
				Config: secretVersionConfig(fake, fmt.Sprintf(`payload_wo = %q
  payload_wo_version = 1
  enabled = true`, payload1), ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(secretVersion, plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretVersion, "state", "ENABLED"),
					checkVersions(fake, secretmanagerv1beta1.SecretVersion_ENABLED),
				),
			},
			// The payload alone, changed, plans nothing: Terraform can't see
			// it. Only a new payload_wo_version adds another version.
			{
				Config: secretVersionConfig(fake, fmt.Sprintf(`payload_wo = %q
  payload_wo_version = 1`, payload2), ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(secretVersion, plancheck.ResourceActionNoop),
				}},
				Check: checkPayload(fake, 1, payload1),
			},
			{
				Config: secretVersionConfig(fake, fmt.Sprintf(`payload_wo = %q
  payload_wo_version = 2`, payload2), ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(secretVersion, plancheck.ResourceActionReplace),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretVersion, "name", versionPrefix+"2"),
					resource.TestCheckResourceAttr(secretVersion, "version", "2"),
					resource.TestCheckResourceAttr(secretVersion, "payload_wo_version", "2"),
					// The first is destroyed, its payload gone, and the second added.
					checkVersions(fake, secretmanagerv1beta1.SecretVersion_DELETED, secretmanagerv1beta1.SecretVersion_ENABLED),
					checkPayload(fake, 2, payload2),
					func(*terraform.State) error {
						if p, ok := fake.payload(versionPrefix + "1"); ok {
							return fmt.Errorf("the destroyed version still holds %q", p)
						}
						return nil
					},
					checkPayloadNowhere(payload2),
				),
			},
			// Adopted by name. The API never returns the payload, nor the
			// version that replaces it, which the configuration sets.
			{
				Config: secretVersionConfig(fake, fmt.Sprintf(`payload_wo = %q
  payload_wo_version = 2`, payload2), ""),
				ResourceName:            secretVersion,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"payload_wo_version"},
			},
			// Removed from the configuration, the version is destroyed.
			{
				Config: secretVersionConfig(fake, "", ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(secretVersion, plancheck.ResourceActionDestroy),
				}},
				Check: checkVersions(fake, secretmanagerv1beta1.SecretVersion_DELETED, secretmanagerv1beta1.SecretVersion_DELETED),
			},
		},
		CheckDestroy: func(*terraform.State) error {
			var versionCalls []string
			for _, call := range fake.mutations() {
				if strings.Contains(call, "/versions") || strings.Contains(call, ":addVersion") {
					versionCalls = append(versionCalls, strings.TrimPrefix(call, "POST "+secretDBName))
				}
			}
			want := []string{
				":addVersion",
				"/versions/1:disable",
				"/versions/1:enable",
				// The replacement: the old one is destroyed, then the new added.
				"/versions/1:destroy",
				":addVersion",
				"/versions/2:destroy",
			}
			if !slices.Equal(versionCalls, want) {
				return fmt.Errorf("the version calls were %v, not %v", versionCalls, want)
			}
			return nil
		},
	})
}

func TestASecretVersionWithAPlainPayloadHoldsItInTheStateAndReplacesWhenItChanges(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeSecretManager(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{
			// Created disabled: added, then disabled.
			{
				Config: secretVersionConfig(fake, `payload = "plain-1"
  enabled = false`, ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretVersion, "payload", "plain-1"),
					resource.TestCheckResourceAttr(secretVersion, "state", "DISABLED"),
					resource.TestCheckResourceAttr(secretVersion, "enabled", "false"),
					resource.TestCheckNoResourceAttr(secretVersion, "payload_wo"),
					checkPayload(fake, 1, "plain-1"),
				),
			},
			// Changed: a new version, as a version never changes.
			{
				Config: secretVersionConfig(fake, `payload = "plain-2"`, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(secretVersion, plancheck.ResourceActionReplace),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretVersion, "name", versionPrefix+"2"),
					resource.TestCheckResourceAttr(secretVersion, "payload", "plain-2"),
					resource.TestCheckResourceAttr(secretVersion, "state", "ENABLED"),
					checkPayload(fake, 2, "plain-2"),
				),
			},
			// Destroyed outside Terraform, it leaves the state at the refresh,
			// and a new version is added.
			{
				PreConfig: func() {
					fake.mu.Lock()
					defer fake.mu.Unlock()
					fake.versions[versionPrefix+"2"].State = secretmanagerv1beta1.SecretVersion_DELETED
					delete(fake.payloads, versionPrefix+"2")
				},
				Config: secretVersionConfig(fake, `payload = "plain-2"`, ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(secretVersion, "name", versionPrefix+"3"),
					checkPayload(fake, 3, "plain-2"),
				),
			},
		},
	})
}

func TestASecretVersionTakesExactlyOnePayload(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeSecretManager(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		Steps: []resource.TestStep{
			{
				Config:      secretVersionConfig(fake, `enabled = true`, ""),
				ExpectError: regexp.MustCompile(`Exactly\s+one\s+is\s+required`),
			},
			{
				Config:      secretVersionConfig(fake, "payload = \"a\"\n  payload_wo = \"b\"", ""),
				ExpectError: regexp.MustCompile(`Exactly\s+one\s+is\s+required`),
			},
			// The API's own limit reaches the user.
			{
				Config:      secretVersionConfig(fake, `payload = "`+strings.Repeat("x", maxPayload+1)+`"`, ""),
				ExpectError: regexp.MustCompile(`BAD_REQUEST`),
			},
		},
	})
}

func TestSecretVersionsAreListedAndReadByName(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeSecretManager(t)
	const data = "data.origincloud_secret_manager_secret_version"

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{{
			Config: secretVersionConfig(fake, `payload = "one"`, `
data "origincloud_secret_manager_secret_version" "latest" {
  name       = "${origincloud_secret_manager_secret.db.name}/versions/latest"
  depends_on = [origincloud_secret_manager_secret_version.v]
}

data "origincloud_secret_manager_secret_versions" "all" {
  project    = "p-1"
  region     = "eu-central1"
  secret     = origincloud_secret_manager_secret.db.id
  depends_on = [origincloud_secret_manager_secret_version.v]
}
`),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(data+".latest", "name", versionPrefix+"1"),
				resource.TestCheckResourceAttr(data+".latest", "state", "ENABLED"),
				resource.TestCheckResourceAttr(data+"s.all", "secret_versions.#", "1"),
				resource.TestCheckResourceAttr(data+"s.all", "secret_versions.0.name", versionPrefix+"1"),
			),
		}},
	})
}

// The version data source reads `latest` after versions were added, a numbered
// one, and the secret's name alone, which is `latest` too; its payload is
// sensitive.
func TestSecretVersionDataSourceReadsLatestAndNumbered(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeSecretManager(t)
	const data = "data.origincloud_secret_manager_secret_version."
	reads := `
data "origincloud_secret_manager_secret_version" "latest" {
  name       = "${origincloud_secret_manager_secret.db.name}/versions/latest"
  depends_on = [origincloud_secret_manager_secret_version.v]
}

data "origincloud_secret_manager_secret_version" "first" {
  name       = "${origincloud_secret_manager_secret.db.name}/versions/1"
  depends_on = [origincloud_secret_manager_secret_version.v]
}

data "origincloud_secret_manager_secret_version" "default" {
  name       = origincloud_secret_manager_secret.db.name
  depends_on = [origincloud_secret_manager_secret_version.v]
}
`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{
			{
				Config: secretVersionConfig(fake, `payload = "one"`, reads),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(data+"latest", "name", versionPrefix+"1"),
					resource.TestCheckResourceAttr(data+"latest", "payload", "one"),
					resource.TestCheckResourceAttr(data+"latest", "state", "ENABLED"),
					resource.TestCheckResourceAttr(data+"default", "name", versionPrefix+"1"),
					resource.TestCheckResourceAttr(data+"default", "payload", "one"),
				),
			},
			// Another version, which `latest` follows; the numbered one is still
			// the first.
			{
				Config: secretVersionConfig(fake, `payload = "one"`, `
resource "origincloud_secret_manager_secret_version" "w" {
  project    = "p-1"
  region     = "eu-central1"
  secret     = origincloud_secret_manager_secret.db.id
  payload    = "two"
  depends_on = [origincloud_secret_manager_secret_version.v]
}
`+strings.ReplaceAll(reads, "origincloud_secret_manager_secret_version.v]", "origincloud_secret_manager_secret_version.w]")),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(data+"latest", "name", versionPrefix+"2"),
					resource.TestCheckResourceAttr(data+"latest", "payload", "two"),
					resource.TestCheckResourceAttr(data+"default", "payload", "two"),
					resource.TestCheckResourceAttr(data+"first", "name", versionPrefix+"1"),
					resource.TestCheckResourceAttr(data+"first", "payload", "one"),
				),
			},
		},
	})
}

// The payload is a sensitive attribute: the plan and the output hide it, and
// a version that isn't enabled has none to read.
func TestSecretVersionDataSourcePayloadIsSensitive(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeSecretManager(t)
	reads := `
data "origincloud_secret_manager_secret_version" "latest" {
  name       = "${origincloud_secret_manager_secret.db.name}/versions/latest"
  depends_on = [origincloud_secret_manager_secret_version.v]
}

output "payload" {
  value = data.origincloud_secret_manager_secret_version.latest.payload
}
`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{
			// An output of a sensitive value must be marked sensitive: without
			// it Terraform refuses the configuration.
			{
				Config:      secretVersionConfig(fake, `payload = "s3cret"`, reads),
				ExpectError: regexp.MustCompile(`(?s)sensitive`),
			},
			{
				Config: secretVersionConfig(fake, `payload = "s3cret"`, strings.Replace(reads, `latest.payload
}`, `latest.payload
  sensitive = true
}`, 1)),
				Check: resource.TestCheckResourceAttr("data.origincloud_secret_manager_secret_version.latest", "payload", "s3cret"),
			},
			// Disabled, the version has no payload to read: the API's answer
			// reaches the user.
			{
				Config: secretVersionConfig(fake, "payload = \"s3cret\"\n  enabled = false", `
data "origincloud_secret_manager_secret_version" "one" {
  name       = "${origincloud_secret_manager_secret.db.name}/versions/1"
  depends_on = [origincloud_secret_manager_secret_version.v]
}
`),
				ExpectError: regexp.MustCompile(`CONFLICT`),
			},
		},
	})
}
