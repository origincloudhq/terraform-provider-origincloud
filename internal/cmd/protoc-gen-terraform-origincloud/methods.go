package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// A method not managed is one of the API's that no resource or data source
// calls, such as a query over a moving window of time series, which a data
// source would answer differently at every plan.
//
// Every method of a service the provider generates for is called by a
// generated resource or data source, or declared here, by the API's name,
// with the reason: one that is neither fails generation, so that a method
// the API adds isn't left out unnoticed. Each declaration is checked
// against the API when generating: one whose method is missing, or that a
// resource or data source calls, fails generation. A declaration of a
// package the API doesn't have yet is left until it does, as a secret is,
// and so is one marked ahead of the API, of a method it doesn't have yet.
type notManaged struct {
	// method is the API's, such as
	// origincloud.observability.v1beta1.MetricService.QueryTimeSeries.
	method protoreflect.FullName
	// reason says why no resource or data source calls it.
	reason string
	// ahead marks a declaration made before the API has the method, so
	// that the API change can pass this check: while no service has the
	// method it is skipped, once it has, it is checked like any other. An
	// unmarked declaration of a missing method fails. Remove the mark
	// when the provider is regenerated against an API that has it.
	ahead bool
}

var methodsNotManaged = []notManaged{
	{"origincloud.billing.v1beta1.BillingAccountService.StartPaymentMethodSetup", "a redirect to the payment provider, completed in a browser", false},
	{"origincloud.billing.v1beta1.BillingAccountService.ConfirmPaymentMethodSetup", "completes a setup started in a browser", false},
	{"origincloud.billing.v1beta1.BillingAccountService.ListProjectBillingInfo", "lists by account what each project's origincloud_billing_project_billing_info holds", false},
	{"origincloud.billing.v1beta1.CostService.QueryBillingAccountCost", "a report over a window of time, not state: its answer changes at every plan", false},
	{"origincloud.billing.v1beta1.CostService.QueryOrganizationCost", "a report over a window of time, not state: its answer changes at every plan", false},
	{"origincloud.billing.v1beta1.CostService.QueryProjectCost", "a report over a window of time, not state: its answer changes at every plan", false},
	{"origincloud.billing.v1beta1.CostService.QueryProjectUsage", "a report over a window of time, not state: its answer changes at every plan", false},
	{"origincloud.billing.v1beta1.LegalDocumentService.DownloadLegalDocumentVersion", "a download of the document's text, not state", false},
	{"origincloud.billing.v1beta1.LegalAcceptanceService.AcceptLegalDocuments", "a person's acceptance of the terms, which a configuration can't give on their behalf", false},
	{"origincloud.billing.v1beta1.LegalAcceptanceService.QueryLegalRequirements", "what an organization still has to accept at the moment it asks, not state", false},
	{"origincloud.billing.v1beta1.PriceListService.GetPriceList", "the prices in effect now, which no configuration sets or refers to", false},
	{"origincloud.compute.v1beta1.LaunchTemplateService.DeleteLaunchTemplateVersion", "a version is a revision of the template's recipe and stays with the template's history; deleting origincloud_compute_launch_template deletes them all", false},
	{"origincloud.compute.v1beta1.InstanceService.StartInstance", "a change of an instance's power state, an action rather than configuration", false},
	{"origincloud.compute.v1beta1.InstanceService.StopInstance", "a change of an instance's power state, an action rather than configuration", false},
	{"origincloud.dns.v1beta1.HostedZoneService.VerifyHostedZone", "checks a public zone's challenge now, which the platform also checks on its own; the TXT record it checks is created after the zone, often with another provider", false},
	{"origincloud.dns.v1beta1.RecordSetService.BatchChangeRecordSets", "several record sets' changes at once, which each origincloud_dns_record_set makes on its own", false},
	{"origincloud.iam.v1beta1.PermissionService.TestIamPermissions", "a check of the caller's own permissions, not state", false},
	{"origincloud.iam.v1beta1.RoleService.UndeleteRole", "cancels a deletion, an action rather than configuration", false},
	{"origincloud.network.v1beta1.ResolverPolicyService.SetDefaultResolverPolicy", "moves the project's default to another policy, which has no clear to pair it with", false},
	{"origincloud.iam.v1beta1.UserService.ActivatePendingRoleBindings", "activates the roles granted to the caller's own verified email address, an action of the person signing in rather than configuration", false},
	{"origincloud.iam.v1beta1.UserService.LookupUser", "finds a user by an email address, which origincloud_iam_user doesn't take", false},
	{"origincloud.kubernetes.v1beta1.ClusterService.GetBreakGlassCredentials", "issues a new short-lived administrator credential with a new private key at every call, an action whose answer is a secret that would land in the state", true},
	{"origincloud.kubernetes.v1beta1.ClusterService.GenerateNodeJoinToken", "a node's own call as it boots, with its instance credential, which no person's or configuration's credential may make; its answer is a single-use secret", true},
	{"origincloud.kubernetes.v1beta1.NodePoolService.RemoveNodes", "removes the nodes a caller names, once, an action rather than configuration; node_count of origincloud_kubernetes_node_pool sets how many there are", true},
	{"origincloud.kubernetes.v1beta1.NodePoolService.ResizeNodePool", "the cluster autoscaler's change of an autoscaled node pool's count, an action rather than configuration; origincloud_kubernetes_node_pool sets the count, or its minimum and maximum", true},
	{"origincloud.kms.v1beta1.GrantService.RenewGrant", "extends a grant's lifetime, an action rather than configuration", false},
	{"origincloud.kms.v1beta1.KeyService.Decrypt", "a cryptographic operation on data, not state", false},
	{"origincloud.kms.v1beta1.KeyService.Encrypt", "a cryptographic operation on data, not state", false},
	{"origincloud.kms.v1beta1.KeyService.GenerateDataKey", "a cryptographic operation that answers with new key material at every call", false},
	{"origincloud.kms.v1beta1.KeyService.RotateKey", "an action that adds a key version, rather than configuration", false},
	{"origincloud.kms.v1beta1.KeyService.Sign", "a cryptographic operation on data, not state", false},
	{"origincloud.kms.v1beta1.KeyService.UndeleteKey", "cancels a scheduled deletion, an action rather than configuration", false},
	{"origincloud.kms.v1beta1.KeyService.RetireEncryptionContext", "retires a context of a key the platform manages, which only a platform service agent may call and no customer role holds", false},
	{"origincloud.secretmanager.v1beta1.SecretManagerService.RestoreSecret", "brings a deleted secret back within its recovery window with every version as it was, which creating a secret does not do: the API refuses a create with the id of a deleted secret still in its window with CONFLICT, and so does the provider, rather than silently reviving old payloads; restore it with the CLI or the console, or destroy it with force_delete to free the id", false},
	{"origincloud.observability.v1beta1.MetricService.QueryTimeSeries", "a query over a moving window of time series, not state: its answer changes at every plan", false},
	{"origincloud.observability.v1beta1.MetricService.ListMetricDescriptors", "lists the platform's metric catalog, which no configuration sets or refers to", true},
	{"origincloud.observability.v1beta1.MetricService.QueryTopTimeSeries", "reads a project's busiest resources' metrics, which no configuration sets or refers to", true},
	{"origincloud.pvs.v1beta1.VolumeService.ImportVolume", "a second create, from a downloaded disk image; origincloud_pvs_volume creates one empty or from a snapshot", false},
	{"origincloud.sts.v1beta1.SecurityTokenService.AssumeServiceAccount", "exchanges a credential for a short-lived token, an action whose answer is a secret that changes at every call", false},
	{"origincloud.support.v1beta1.CaseService.CloseCase", "support cases are created outside Terraform, so read only", false},
	{"origincloud.support.v1beta1.CaseService.ReopenCase", "support cases are created outside Terraform, so read only", false},
	{"origincloud.iam.v1beta1.HmacKeyService.RotateHmacKey", "issues a new key with a new secret and deletes the old one, an action whose answer would land in the state", true},
	{"origincloud.objectstorage.v1beta1.ObjectStorageService.SetBucketHmacKeyAccess", "switches whether a bucket accepts HMAC keys, a permission of its own that whoever may manage a bucket doesn't hold; switch it with the CLI or the API", true},
	{"origincloud.objectstorage.v1beta1.ObjectStorageService.SetBucketPublicAccess", "switches whether anyone may read a bucket's objects without a credential, a permission of its own that whoever may manage a bucket doesn't hold; switch it with the CLI or the API", true},
	{"origincloud.objectstorage.v1beta1.ObjectStorageService.SetBucketWebsite", "sets or removes a bucket's static website, a permission of its own that whoever may manage a bucket doesn't hold; set it with the CLI or the API", true},
	{"origincloud.compute.v1beta1.InstanceService.GetInstanceSerialOutput", "reads what a guest wrote to its serial port, output and not state, which can hold secrets that would land in the state; read it with the CLI or the API", true},
	{"origincloud.objectstorage.v1beta1.ObjectStorageService.GetBucketVersioning", "reads a bucket's versioning, which no resource manages yet; read it with the CLI or the API", true},
	{"origincloud.objectstorage.v1beta1.ObjectStorageService.SetBucketVersioning", "sets a bucket's versioning, which no resource manages yet; set it with the CLI or the API", true},
	{"origincloud.objectstorage.v1beta1.ObjectStorageService.SetBucketDefaultRetention", "sets or removes a bucket's default retention, which no resource manages yet; set it with the CLI or the API", true},
	{"origincloud.kubernetes.v1beta1.ClusterService.GetBreakGlassCredentials", "issues a new short-lived administrator credential with a new private key at every call, an action whose answer is a secret that would land in the state", true},
}

// methodsCalled are the methods the generated resources and data sources
// call, and the creates of types created outside Terraform, whose reason
// outside.go declares.
var methodsCalled = map[protoreflect.FullName]bool{}

// callMethods records the methods t's generated code calls.
func callMethods(t resourceType) {
	methods := []*protogen.Method{t.get, t.list}
	if t.managed() {
		methods = append(methods, t.create, t.update, t.del)
	}
	for _, m := range methods {
		if m != nil {
			methodsCalled[m.Desc.FullName()] = true
		}
	}
}

// checkMethodsCalled fails on every method of files' services that nothing
// calls and isn't declared not managed, and on every declaration of a
// method that is called or that the API doesn't have, in one of the API's
// packages, those of files.
func checkMethodsCalled(files []*protogen.File) error {
	var failures []error
	served := map[protoreflect.FullName]bool{}
	for _, f := range files {
		if !f.Generate {
			continue
		}
		for _, s := range f.Services {
			if host, _ := proto.GetExtension(s.Desc.Options(), annotations.E_DefaultHost).(string); host == "" {
				continue // served by every service, such as operations
			}
			for _, m := range s.Methods {
				name := m.Desc.FullName()
				served[name] = true
				declared := slices.ContainsFunc(methodsNotManaged, func(n notManaged) bool { return n.method == name })
				switch {
				case methodsCalled[name] && declared:
					failures = append(failures, fmt.Errorf("%s is declared not managed by Terraform, but a resource or data source calls it", name))
				case !methodsCalled[name] && !declared:
					failures = append(failures, fmt.Errorf("%s: no resource or data source calls it, and it isn't declared not managed by Terraform", name))
				}
			}
		}
	}
	for _, n := range methodsNotManaged {
		published := slices.ContainsFunc(files, func(f *protogen.File) bool {
			return strings.HasPrefix(string(n.method), string(f.Desc.Package())+".")
		})
		if published && !served[n.method] && !n.ahead {
			failures = append(failures, fmt.Errorf("not managed by Terraform: no method %s", n.method))
		}
	}
	return errors.Join(failures...)
}
