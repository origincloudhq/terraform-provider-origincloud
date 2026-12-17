package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const deployBinding = "origincloud_iam_role_binding.deploy"

// bindingConfig returns a configuration of one binding, of parent, the
// lines naming it.
func bindingConfig(fake *fakeIAM, parent string) string {
	return iamProvider(fake) + fmt.Sprintf(`
resource "origincloud_iam_role_binding" "deploy" {
  %s
  member = "//iam.origincloudapis.eu/users/u-ana"
  role   = "//iam.origincloudapis.eu/roles/viewer"
}
`, parent)
}

// only says that the fake holds the organization's owner and the bindings
// whose names match, one each.
func (f *fakeIAM) only(patterns ...string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.bindings) != len(patterns)+1 {
		return fmt.Errorf("%d bindings, not %d besides the owner", len(f.bindings)-1, len(patterns))
	}
next:
	for _, pattern := range patterns {
		for name := range f.bindings {
			if regexp.MustCompile(pattern).MatchString(name) {
				continue next
			}
		}
		return fmt.Errorf("no binding %s", pattern)
	}
	return nil
}

func TestAProjectsRoleBindingIsCreatedImportedReplacedAndDestroyed(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeIAM(t)
	inProject := bindingConfig(fake, `project = "p-1"`)
	replaced := func() resource.ConfigPlanChecks {
		return resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
			plancheck.ExpectResourceAction(deployBinding, plancheck.ResourceActionReplace),
		}}
	}
	held := func(pattern string) resource.TestCheckFunc {
		return func(*terraform.State) error { return fake.only(pattern) }
	}
	var name string

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{
			{
				Config: inProject,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestMatchResourceAttr(deployBinding, "name", regexp.MustCompile(`^projects/p-1/roleBindings/rb-[0-9]+$`)),
					checkFullName(deployBinding),
					resource.TestCheckResourceAttr(deployBinding, "project", "p-1"),
					resource.TestCheckNoResourceAttr(deployBinding, "organization"),
					held(`^projects/p-1/roleBindings/`),
					func(s *terraform.State) error {
						name = s.RootModule().Resources[deployBinding].Primary.Attributes["name"]
						return nil
					},
				),
			},
			// Imported by either form of its name.
			{Config: inProject, ResourceName: deployBinding, ImportState: true, ImportStateVerify: true},
			{
				Config: inProject, ResourceName: deployBinding, ImportState: true, ImportStateVerify: true,
				ImportStateIdFunc: func(*terraform.State) (string, error) { return name, nil },
			},
			// Another project, then the organization, then back: each
			// parent replaces the binding.
			{Config: bindingConfig(fake, `project = "p-2"`), ConfigPlanChecks: replaced(), Check: held(`^projects/p-2/roleBindings/`)},
			{
				Config:           bindingConfig(fake, `organization = "acme"`),
				ConfigPlanChecks: replaced(),
				Check: resource.ComposeAggregateTestCheckFunc(
					held(`^organizations/acme/roleBindings/`),
					resource.TestCheckResourceAttr(deployBinding, "organization", "acme"),
					resource.TestCheckNoResourceAttr(deployBinding, "project"),
				),
			},
			{Config: inProject, ConfigPlanChecks: replaced(), Check: held(`^projects/p-1/roleBindings/`)},
			// A name of neither pattern isn't imported.
			{
				Config: inProject, ResourceName: deployBinding, ImportState: true, ImportStateId: "folders/f/roleBindings/rb-1",
				ExpectError: regexp.MustCompile(`isn't a name of the form\s+organizations/\{organization\}/roleBindings/\{role_binding\}\s+or\s+projects/\{project\}/roleBindings/\{role_binding\}`),
			},
			{Config: bindingConfig(fake, ""), ExpectError: regexp.MustCompile(`Set exactly one of organization and project; 0 are set`)},
			{Config: bindingConfig(fake, `organization = "acme"`+"\n"+`project = "p-1"`), ExpectError: regexp.MustCompile(`Set exactly one of organization and project; 2 are set`)},
			{Config: bindingConfig(fake, `project = "//resourcemanager.origincloudapis.eu/projects/p-1"`), ExpectError: regexp.MustCompile(`value must be an id`)},
			{Config: inProject},
		},
		CheckDestroy: func(*terraform.State) error { return fake.only() },
	})
}

// The organization's list has every binding, its projects' included, and
// can be limited to one project's; a project's has its own alone.
func TestRoleBindingsAreListedUnderEitherParent(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeIAM(t)
	config := bindingConfig(fake, `project = "p-1"`) + `
resource "origincloud_iam_role_binding" "other" {
  project = "p-2"
  member  = "//iam.origincloudapis.eu/users/u-bo"
  role    = "//iam.origincloudapis.eu/roles/viewer"
}
`
	lists := config + `
data "origincloud_iam_role_bindings" "acme" {
  organization = "acme"
}

data "origincloud_iam_role_bindings" "filtered" {
  organization = "acme"
  project      = "p-1"
}

data "origincloud_iam_role_bindings" "project" {
  project = "p-1"
}
`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{
			{Config: config},
			{
				Config: lists,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("data.origincloud_iam_role_bindings.acme", "role_bindings.#", "3"),
					resource.TestCheckResourceAttr("data.origincloud_iam_role_bindings.filtered", "role_bindings.#", "1"),
					resource.TestCheckResourceAttrPair("data.origincloud_iam_role_bindings.filtered", "role_bindings.0.name", deployBinding, "name"),
					resource.TestCheckResourceAttr("data.origincloud_iam_role_bindings.project", "role_bindings.#", "1"),
					resource.TestCheckResourceAttrPair("data.origincloud_iam_role_bindings.project", "role_bindings.0.name", deployBinding, "name"),
				),
			},
			{
				Config:      iamProvider(fake) + `data "origincloud_iam_role_bindings" "none" {}`,
				ExpectError: regexp.MustCompile(`Set organization or project`),
			},
			{Config: config},
		},
	})
}

// A state written by v0.59.0, whose bindings were the organization's and
// held the project or service account they were limited to, is upgraded
// and plans no changes once refreshed from the API as it is now: a
// project's binding is named under the project, and one limited to a
// service account is the organization's, listing it in resources.
//
// The states are written by hand after the schema of v0.59.0, whose
// version is 3 and which held "" for the field not set.
func TestARoleBindingStateOfV0590Upgrades(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	ctx := context.Background()
	const (
		typeName = "origincloud_iam_role_binding"
		member   = "//iam.origincloudapis.eu/users/u-ana"
		role     = "//iam.origincloudapis.eu/roles/viewer"
		account  = "//iam.origincloudapis.eu/organizations/acme/serviceAccounts/sa-1"
		old      = "organizations/acme/roleBindings/rb-7"
		inOrg    = old
		inP1     = "projects/p-1/roleBindings/rb-7"
	)
	recorded := map[string]any{
		"id": full("iam", old), "organization": "acme", "name": old, "member": member, "role": role,
		"project": "", "service_account": "", "creator": "//iam.origincloudapis.eu/users/u-me",
		"create_time": "2026-11-01T12:00:00Z", "state": "STATE_UNSPECIFIED", "resources": nil,
	}
	for _, tc := range []struct {
		name            string
		changed         map[string]any
		binding         string
		resources       []string
		organization    string
		project         string
		configuredExtra string
	}{
		{name: "the project's full name", changed: map[string]any{"project": "//resourcemanager.origincloudapis.eu/projects/p-1"}, binding: inP1, project: "p-1"},
		{name: "the project's relative name", changed: map[string]any{"project": "projects/p-1"}, binding: inP1, project: "p-1"},
		{name: "the organization", binding: inOrg, organization: "acme"},
		{name: "a service account", changed: map[string]any{"service_account": account}, binding: inOrg, organization: "acme", resources: []string{account}, configuredExtra: "resources"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := newFakeIAM(t)
			fake.bindings[tc.binding] = &iamBinding{
				name: tc.binding, role: role, creator: "//iam.origincloudapis.eu/users/" + iamCaller, user: "u-ana", resources: tc.resources,
			}
			provider, schemas := configuredProvider(t, fake.URL)
			schema := schemas.ResourceSchemas[typeName]
			state := maps.Clone(recorded)
			maps.Copy(state, tc.changed)
			raw, err := json.Marshal(state)
			if err != nil {
				t.Fatal(err)
			}
			upgraded, err := provider.UpgradeResourceState(ctx, &tfprotov6.UpgradeResourceStateRequest{
				TypeName: typeName, Version: 3, RawState: &tfprotov6.RawState{JSON: raw},
			})
			if err != nil || len(upgraded.Diagnostics) > 0 {
				t.Fatalf("upgrading: %v %v", err, upgraded.Diagnostics)
			}
			after, err := upgraded.UpgradedState.Unmarshal(schema.ValueType())
			if err != nil {
				t.Fatal(err)
			}
			var attrs map[string]tftypes.Value
			if err := after.As(&attrs); err != nil {
				t.Fatal(err)
			}
			for attribute, want := range map[string]string{
				"name": tc.binding, "id": full("iam", tc.binding), "organization": tc.organization, "project": tc.project,
			} {
				expected := tftypes.NewValue(tftypes.String, want)
				if want == "" {
					expected = tftypes.NewValue(tftypes.String, nil)
				}
				if !attrs[attribute].Equal(expected) {
					t.Errorf("the upgraded %s is %v, not %q", attribute, attrs[attribute], want)
				}
			}
			if _, ok := attrs["service_account"]; ok {
				t.Error("the upgraded state still has service_account")
			}

			read, err := provider.ReadResource(ctx, &tfprotov6.ReadResourceRequest{TypeName: typeName, CurrentState: upgraded.UpgradedState})
			if err != nil || len(read.Diagnostics) > 0 {
				t.Fatalf("reading: %v %v", err, read.Diagnostics)
			}
			refreshed, err := read.NewState.Unmarshal(schema.ValueType())
			if err != nil {
				t.Fatal(err)
			}
			set := map[string]bool{"member": true, "role": true, "organization": tc.organization != "", "project": tc.project != ""}
			if tc.configuredExtra != "" {
				set[tc.configuredExtra] = true
			}
			planned := plannedByTerraform(t, provider, typeName, schema, refreshed, set, nil)
			if len(planned.Diagnostics) > 0 {
				t.Fatalf("planning: %v", planned.Diagnostics)
			}
			if len(planned.RequiresReplace) > 0 {
				t.Errorf("the binding would be replaced for %v", planned.RequiresReplace)
			}
			plan, err := planned.PlannedState.Unmarshal(schema.ValueType())
			if err != nil {
				t.Fatal(err)
			}
			if !plan.Equal(refreshed) {
				t.Errorf("the binding plans changes:\nstate: %v\nplan:  %v", refreshed, plan)
			}
		})
	}
}
