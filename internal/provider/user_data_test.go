package provider

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

const userDataRecipe = `instance_type = "//compute.origincloudapis.eu/instanceTypes/gp1.core.2"
  image_family  = "//compute.origincloudapis.eu/imageFamilies/ubuntu-24-04-minimal"
  %s`

// userDataOf returns the user data the fake holds for the instance the
// state names.
func userDataOf(fake *fakeCompute, s *terraform.State) []byte {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return fake.userData[s.RootModule().Resources[computeInstance].Primary.Attributes["name"]]
}

// checkUserData checks the user data the fake holds for the instance.
func checkUserData(fake *fakeCompute, want []byte) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		if got := userDataOf(fake, s); !bytes.Equal(got, want) {
			return fmt.Errorf("the instance has %d bytes of user data, want %d", len(got), len(want))
		}
		return nil
	}
}

func TestAnInstanceTakesUserDataThatChangesInPlaceOnlyWhileStopped(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeCompute(t)
	var first, second string
	remember := func(into *string) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			*into = s.RootModule().Resources[computeInstance].Primary.Attributes["name"]
			return nil
		}
	}
	userData := tfjsonpath.New("user_data")
	gzipped := []byte{0x1f, 0x8b, 0x08, 0x00, 0xff, 0xfe, 0x00, 0x80}
	cloudConfig := "#cloud-config\nhostname: web\n"
	configure := func(extra string) string { return computeConfig(fake, fmt.Sprintf(userDataRecipe, extra), "") }
	callsOf := func(suffix string) int {
		return len(slices.DeleteFunc(fake.mutations(), func(c string) bool { return !strings.HasSuffix(c, suffix) }))
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{
			// Launched with it, as the recipe's user data; the state keeps what
			// was configured, and the plan doesn't show it.
			{
				Config: configure(`user_data = "#cloud-config\nhostname: web\n"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectSensitiveValue(computeInstance, userData),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					remember(&first),
					checkUserData(fake, []byte(cloudConfig)),
					resource.TestCheckResourceAttr(computeInstance, "user_data", cloudConfig),
					resource.TestCheckNoResourceAttr(computeInstance, "user_data_base64"),
					func(*terraform.State) error {
						if callsOf("/instances:launch") != 1 || callsOf("/instances") != 0 {
							return fmt.Errorf("an instance with user data is launched from its recipe: %v", fake.mutations())
						}
						return nil
					},
				),
			},
			// The same configuration is no change.
			{
				Config:             configure(`user_data = "#cloud-config\nhostname: web\n"`),
				PlanOnly:           true,
				ExpectNonEmptyPlan: false,
			},
			// Running, a change replaces the instance.
			{
				Config: configure(`user_data = "#cloud-config\nhostname: db\n"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(computeInstance, plancheck.ResourceActionReplace),
					plancheck.ExpectSensitiveValue(computeInstance, userData),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					remember(&second),
					checkUserData(fake, []byte("#cloud-config\nhostname: db\n")),
					func(*terraform.State) error {
						if first == second {
							return fmt.Errorf("%s wasn't replaced", first)
						}
						return nil
					},
				),
			},
			// Stopped, a change is made in place, and waited for.
			{
				PreConfig: func() { fake.stop(second) },
				Config:    configure(`user_data = "#cloud-config\nhostname: cache\n"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(computeInstance, plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					checkUserData(fake, []byte("#cloud-config\nhostname: cache\n")),
					resource.TestCheckResourceAttr(computeInstance, "user_data", "#cloud-config\nhostname: cache\n"),
					resource.TestCheckResourceAttrPtr(computeInstance, "name", &second),
					func(*terraform.State) error {
						if callsOf("/userData:set") != 1 {
							return fmt.Errorf("one change in place wanted: %v", fake.mutations())
						}
						return nil
					},
				),
			},
			// The same bytes written as base64 change nothing in the API.
			{
				Config: configure(`user_data_base64 = base64encode("#cloud-config\nhostname: cache\n")`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(computeInstance, plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					checkUserData(fake, []byte("#cloud-config\nhostname: cache\n")),
					resource.TestCheckNoResourceAttr(computeInstance, "user_data"),
					resource.TestCheckResourceAttr(computeInstance, "user_data_base64", base64.StdEncoding.EncodeToString([]byte("#cloud-config\nhostname: cache\n"))),
					func(*terraform.State) error {
						if callsOf("/userData:set") != 1 {
							return fmt.Errorf("the same bytes were set again: %v", fake.mutations())
						}
						return nil
					},
				),
			},
			// Data that isn't text, as base64.
			{
				Config: configure(`user_data_base64 = "` + base64.StdEncoding.EncodeToString(gzipped) + `"`),
				Check:  checkUserData(fake, gzipped),
			},
			// Removed.
			{
				Config: configure(``),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(computeInstance, plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					checkUserData(fake, nil),
					resource.TestCheckNoResourceAttr(computeInstance, "user_data"),
					resource.TestCheckNoResourceAttr(computeInstance, "user_data_base64"),
				),
			},
			// Both, or too much, is refused at plan time, without the value.
			{
				Config:      configure(`user_data = "a"` + "\n  " + `user_data_base64 = "YQ=="`),
				ExpectError: regexp.MustCompile(`cannot be set together with`),
			},
			{
				Config:      configure(`user_data_base64 = "not base64!"`),
				ExpectError: regexp.MustCompile(`isn't valid base64`),
			},
			{
				Config:      configure(`user_data = format("%16385s", "x")`),
				ExpectError: regexp.MustCompile(`The value is 16385 bytes, at most 16384`),
			},
			{
				Config:      configure(`user_data_base64 = base64encode(format("%16385s", "x"))`),
				ExpectError: regexp.MustCompile(`The value is 16385 bytes, at most 16384`),
			},
			// A valid configuration again, which the destroy needs.
			{Config: configure(``), PlanOnly: true},
		},
	})
}

func TestAnInstanceWithoutUserDataIsCreatedPlainly(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeCompute(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{{
			Config: computeConfig(fake, fmt.Sprintf(userDataRecipe, ""), ""),
			Check: func(*terraform.State) error {
				if calls := fake.mutations(); !slices.ContainsFunc(calls, func(c string) bool { return strings.HasSuffix(c, "/instances") }) ||
					slices.ContainsFunc(calls, func(c string) bool { return strings.HasSuffix(c, ":launch") }) {
					return fmt.Errorf("an instance without user data is created, not launched: %v", calls)
				}
				return nil
			},
		}},
	})
}

func TestAnInstanceImportedReadsItsUserDataWhenTheCallerMay(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeCompute(t)
	gzipped := []byte{0x1f, 0x8b, 0x08, 0x00, 0xff, 0xfe, 0x00, 0x80}
	configure := func(extra string) string { return computeConfig(fake, fmt.Sprintf(userDataRecipe, extra), "") }
	var name string

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{
			{
				Config: configure(`user_data = "#!/bin/sh\necho hi\n"`),
				Check: func(s *terraform.State) error {
					name = s.RootModule().Resources[computeInstance].Primary.Attributes["name"]
					return nil
				},
			},
			// With the permission: text as text.
			{
				ResourceName:      computeInstance,
				ImportState:       true,
				ImportStateVerify: true,
			},
			// Without it, unset, and no error.
			{
				PreConfig:               func() { fake.mu.Lock(); fake.denyUserDataRead = true; fake.mu.Unlock() },
				ResourceName:            computeInstance,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"user_data"},
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					for _, key := range []string{"user_data", "user_data_base64"} {
						if v, ok := states[0].Attributes[key]; ok {
							return fmt.Errorf("%s is set to %q although the caller may not read it", key, v)
						}
					}
					return nil
				},
			},
			// Bytes that aren't UTF-8 come as base64.
			{
				PreConfig: func() {
					fake.mu.Lock()
					fake.denyUserDataRead = false
					fake.userData[name] = gzipped
					fake.mu.Unlock()
				},
				ResourceName: computeInstance,
				ImportState:  true,
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					if got := states[0].Attributes["user_data_base64"]; got != base64.StdEncoding.EncodeToString(gzipped) {
						return fmt.Errorf("user_data_base64 is %q", got)
					}
					if _, ok := states[0].Attributes["user_data"]; ok {
						return fmt.Errorf("user_data is set")
					}
					return nil
				},
			},
		},
	})
}

// An instance launched from a template has the version's user data, unless
// its own overrides it.
func TestAnInstanceLaunchedFromATemplateOverridesItsUserData(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeCompute(t)
	const own = "origincloud_compute_instance.own"
	config := templateConfigTagged(fake, templateType2, `user_data = "from the template"`, "", fmt.Sprintf(`
resource "origincloud_compute_instance" "web" {
  project            = "p-1"
  zone               = "eu-central1-az1"
  launch_template    = origincloud_compute_launch_template.web.id
  network_interfaces = [%q]
}

resource "origincloud_compute_instance" "own" {
  project            = "p-1"
  zone               = "eu-central1-az1"
  launch_template    = origincloud_compute_launch_template.web.id
  network_interfaces = [%q]
  user_data          = "from the instance"
  depends_on         = [origincloud_compute_instance.web]
}
`, computeNetworkInterface, full("network", zone+"/networkInterfaces/eni-2")))
	held := func(instance, want string) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			name := s.RootModule().Resources[instance].Primary.Attributes["name"]
			fake.mu.Lock()
			defer fake.mu.Unlock()
			if got := string(fake.userData[name]); got != want {
				return fmt.Errorf("%s has user data %q, want %q", name, got, want)
			}
			return nil
		}
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{{
			Config: config,
			Check: resource.ComposeAggregateTestCheckFunc(
				held(computeInstance, "from the template"),
				held(own, "from the instance"),
				resource.TestCheckNoResourceAttr(computeInstance, "user_data"),
				resource.TestCheckResourceAttr(own, "user_data", "from the instance"),
			),
		}},
	})
}
