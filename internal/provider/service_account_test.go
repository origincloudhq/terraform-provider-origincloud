package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	iamv1beta1 "go.origincloud.eu/sdk/iam/v1beta1"
)

const appAccount = "origincloud_iam_service_account.app"

// appConfig returns a configuration of the provider calling fake, with a
// WORKLOAD service account in place and a federated credential on it, which
// names the same place.
func appConfig(fake *fakeIAM, place string) string {
	return iamProvider(fake) + fmt.Sprintf(`
resource "origincloud_iam_service_account" "app" {
  %[1]s
  display_name = "App"
  type         = "WORKLOAD"
}

resource "origincloud_iam_federated_credential" "github" {
  %[1]s
  service_account = origincloud_iam_service_account.app.id
  %[2]s
}
`, place, githubActions)
}

func TestAProjectsServiceAccountIsCreatedImportedReadAndDestroyed(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeIAM(t)
	created := appConfig(fake, `project = "p-1"`)
	// Accounts elsewhere, which the project's list leaves out.
	others := `
resource "origincloud_iam_service_account" "org" {
  organization = "acme"
  display_name = "Organization's"
}

resource "origincloud_iam_service_account" "other" {
  project      = "p-2"
  display_name = "Another project's"
}
`
	read := created + others + `
data "origincloud_iam_service_accounts" "p1" {
  project    = "p-1"
  depends_on = [origincloud_iam_service_account.app, origincloud_iam_service_account.org, origincloud_iam_service_account.other]
}

data "origincloud_iam_federated_credentials" "app" {
  project         = "p-1"
  service_account = origincloud_iam_federated_credential.github.service_account
}

data "origincloud_iam_service_account_keys" "app" {
  project         = "p-1"
  service_account = origincloud_iam_service_account.app.id
}

data "origincloud_iam_hmac_keys" "app" {
  project         = "p-1"
  service_account = origincloud_iam_service_account.app.id
}
`
	var account, key, hmacKey string
	projects := regexp.MustCompile(`^//iam\.origincloudapis\.eu/projects/p-1/serviceAccounts/sa-[0-9]+$`)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{
			{
				Config: created,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestMatchResourceAttr(appAccount, "name", regexp.MustCompile(`^projects/p-1/serviceAccounts/sa-[0-9]+$`)),
					resource.TestMatchResourceAttr(appAccount, "id", projects),
					resource.TestMatchResourceAttr(appAccount, "member", projects),
					resource.TestCheckResourceAttr(appAccount, "project", "p-1"),
					resource.TestCheckNoResourceAttr(appAccount, "organization"),
					resource.TestMatchResourceAttr(githubCredential, "name", regexp.MustCompile(`^projects/p-1/serviceAccounts/sa-[0-9]+/federatedCredentials/fc-[0-9]+$`)),
					resource.TestCheckResourceAttrPair(githubCredential, "service_account", appAccount, "id"),
					resource.TestCheckResourceAttr(githubCredential, "project", "p-1"),
					resource.TestCheckNoResourceAttr(githubCredential, "organization"),
					checkFullName(githubCredential),
					func(s *terraform.State) error {
						account = s.RootModule().Resources[appAccount].Primary.Attributes["name"]
						return nil
					},
				),
			},
			// Imported by its relative name, and by its full one.
			{
				Config:            created,
				ResourceName:      appAccount,
				ImportState:       true,
				ImportStateIdFunc: func(*terraform.State) (string, error) { return account, nil },
				ImportStateVerify: true,
			},
			{
				Config:       created,
				ResourceName: appAccount,
				ImportState:  true,
				ImportStateIdFunc: func(*terraform.State) (string, error) {
					return "//iam.origincloudapis.eu/" + account, nil
				},
				ImportStateVerify: true,
			},
			{Config: created, ResourceName: githubCredential, ImportState: true, ImportStateVerify: true},
			{
				PreConfig: func() {
					key, hmacKey = fake.addKey(account), fake.addHmacKey(account)
				},
				Config: read,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("data.origincloud_iam_service_accounts.p1", "service_accounts.#", "1"),
					resource.TestCheckResourceAttrPair("data.origincloud_iam_service_accounts.p1", "service_accounts.0.id", appAccount, "id"),
					resource.TestCheckResourceAttr("data.origincloud_iam_federated_credentials.app", "federated_credentials.#", "1"),
					resource.TestCheckResourceAttrPair("data.origincloud_iam_federated_credentials.app", "federated_credentials.0.name", githubCredential, "name"),
					resource.TestCheckResourceAttr("data.origincloud_iam_service_account_keys.app", "service_account_keys.#", "1"),
					func(s *terraform.State) error {
						return resource.ComposeAggregateTestCheckFunc(
							resource.TestCheckResourceAttr("data.origincloud_iam_service_account_keys.app", "service_account_keys.0.name", key),
							resource.TestCheckResourceAttr("data.origincloud_iam_hmac_keys.app", "hmac_keys.#", "1"),
							resource.TestCheckResourceAttr("data.origincloud_iam_hmac_keys.app", "hmac_keys.0.name", hmacKey),
						)(s)
					},
				),
			},
		},
		CheckDestroy: func(*terraform.State) error {
			fake.mu.Lock()
			defer fake.mu.Unlock()
			for name, a := range fake.serviceAccounts {
				if a.GetState() != iamv1beta1.ServiceAccount_DELETED {
					return fmt.Errorf("the service account %s is %s", name, a.GetState())
				}
			}
			for name, c := range fake.federated {
				if c.GetState() != iamv1beta1.FederatedCredential_DELETED {
					return fmt.Errorf("the federated credential %s is %s", name, c.GetState())
				}
			}
			return nil
		},
	})
}

func TestMovingAServiceAccountToAProjectReplacesIt(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeIAM(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{
			{Config: appConfig(fake, `organization = "acme"`)},
			{
				Config: appConfig(fake, `project = "p-1"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(appAccount, plancheck.ResourceActionReplace),
					plancheck.ExpectResourceAction(githubCredential, plancheck.ResourceActionReplace),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestMatchResourceAttr(appAccount, "name", regexp.MustCompile(`^projects/p-1/serviceAccounts/sa-[0-9]+$`)),
					resource.TestCheckNoResourceAttr(appAccount, "organization"),
					resource.TestCheckResourceAttr(githubCredential, "project", "p-1"),
				),
			},
		},
	})
}

func TestAServiceAccountsPlaceIsCheckedAtPlanTime(t *testing.T) {
	t.Setenv("ORIGINCLOUD_ACCESS_TOKEN", "test-token")
	fake := newFakeIAM(t)
	refused := func(config, message string) resource.TestStep {
		return resource.TestStep{Config: iamProvider(fake) + config, PlanOnly: true, ExpectError: regexp.MustCompile(message)}
	}
	account := func(places string) string {
		return fmt.Sprintf(`
resource "origincloud_iam_service_account" "app" {
  %s
  display_name = "App"
}
`, places)
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{
			refused(account("organization = \"acme\"\n  project = \"p-1\""), `(?s)Exactly one is required.*2\s+are\s+set`),
			refused(account(""), `(?s)Exactly one is required.*0\s+are\s+set`),
			refused(`
resource "origincloud_iam_federated_credential" "github" {
  organization    = "acme"
  service_account = "//iam.origincloudapis.eu/projects/p-1/serviceAccounts/sa-1"
  `+githubActions+`
}
`, `(?s)The service account is elsewhere.*set\s+project\s+in\s+place\s+of\s+organization`),
		},
	})
	if calls := fake.mutations(); len(calls) > 0 {
		t.Errorf("a refused plan called %v", calls)
	}
}
