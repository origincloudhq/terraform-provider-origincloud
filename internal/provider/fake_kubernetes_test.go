package provider

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"cloud.google.com/go/longrunning/autogen/longrunningpb"
	kubernetesv1beta1 "go.origincloud.eu/sdk/kubernetes/v1beta1"
	longrunningv1beta1 "go.origincloud.eu/sdk/longrunning/v1beta1"
	statuspb "google.golang.org/genproto/googleapis/rpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const kubernetesRegion = "projects/p-1/regions/eu-central1"

// kubernetesVersions are the minor versions the fake's region supports.
var kubernetesVersions = []string{"1.31", "1.32", "1.33"}

// fakeKubernetes serves the Kubernetes service's REST API from memory, in
// the region eu-central1 of the project p-1. Creating, deleting and
// changing a node pool, and creating and deleting a cluster, answer with an
// operation that isn't done yet, named in the region
// (projects/{project}/regions/{region}/operations/{operation}), as the
// API's are: the change is visible at once, and the operation is done at
// its first :wait. UpdateCluster answers with the cluster; a new version
// upgrades it, which leaves it UPDATING until it has been read twice, and
// is refused unless the cluster is RUNNING, the version the next minor one
// and no node pool older than the cluster. A cluster is
// created RUNNING, with its endpoint and CA, and refuses a version the
// region doesn't support, and to be deleted while it has node pools. A
// node pool's boot volume is 30 GiB when the create leaves it at 0. Its
// lists answer one item per page.
type fakeKubernetes struct {
	*httptest.Server

	mu        sync.Mutex
	next      int
	clusters  map[string]*kubernetesv1beta1.Cluster
	nodePools map[string]*kubernetesv1beta1.NodePool
	// operations are the operations not waited for yet, by name, as they
	// are once done.
	operations map[string]*longrunningpb.Operation
	// upgrading are the reads left until a cluster's upgrade is done, by
	// its name; upgradeFails ends an upgrade FAILED instead.
	upgrading    map[string]int
	upgradeFails bool
	// upgradePauses makes a node pool's upgrade pause at its second node.
	upgradePauses bool
	// calls are the mutations received, such as
	// "PATCH projects/p-1/regions/eu-central1/clusters/cls-1 tags" or
	// "POST projects/p-1/regions/eu-central1/operations/op-2:wait".
	calls []string
}

func newFakeKubernetes(t *testing.T) *fakeKubernetes {
	f := &fakeKubernetes{
		clusters:   map[string]*kubernetesv1beta1.Cluster{},
		nodePools:  map[string]*kubernetesv1beta1.NodePool{},
		operations: map[string]*longrunningpb.Operation{},
		upgrading:  map[string]int{},
	}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeKubernetes) mutations() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// count returns the number of clusters and of node pools there are.
func (f *fakeKubernetes) count() (clusters, nodePools int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.clusters), len(f.nodePools)
}

func (f *fakeKubernetes) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/v1beta1/")
	segments := strings.Split(path, "/")
	if r.Method != http.MethodGet {
		call := r.Method + " " + path
		if mask := r.URL.Query().Get("updateMask"); mask != "" {
			call += " " + mask
		}
		f.calls = append(f.calls, call)
	}
	body, _ := io.ReadAll(r.Body)

	switch {
	case len(segments) == 6 && segments[4] == "operations" && r.Method == http.MethodPost:
		f.wait(w, strings.TrimSuffix(path, ":wait"))
	case len(segments) == 5 && segments[4] == "clusters" && r.Method == http.MethodGet:
		clusters, next := page(f.clusters, path+"/", r, func(*kubernetesv1beta1.Cluster) bool { return true })
		writeMessage(w, &kubernetesv1beta1.ListClustersResponse{Clusters: clusters, NextPageToken: next})
	case len(segments) == 5 && segments[4] == "clusters" && r.Method == http.MethodPost:
		f.createCluster(w, strings.TrimSuffix(path, "/clusters"), body)
	case len(segments) == 6 && segments[4] == "clusters":
		f.cluster(w, r, path, body)
	case len(segments) == 7 && segments[6] == "nodePools" && r.Method == http.MethodGet:
		pools, next := page(f.nodePools, path+"/", r, func(*kubernetesv1beta1.NodePool) bool { return true })
		writeMessage(w, &kubernetesv1beta1.ListNodePoolsResponse{NodePools: pools, NextPageToken: next})
	case len(segments) == 7 && segments[6] == "nodePools" && r.Method == http.MethodPost:
		f.createNodePool(w, strings.TrimSuffix(path, "/nodePools"), body)
	case len(segments) == 8 && segments[6] == "nodePools":
		f.nodePool(w, r, path, body)
	default:
		writeError(w, http.StatusNotFound, "NOT_FOUND", r.Method+" "+r.URL.Path+" isn't served")
	}
}

// operation answers with an operation on target that isn't done yet, named
// in target's region, which is done with response at its first :wait.
func (f *fakeKubernetes) operation(w http.ResponseWriter, target string, response proto.Message) {
	f.next++
	region := strings.Join(strings.Split(target, "/")[:4], "/")
	metadata, _ := anypb.New(&longrunningv1beta1.OperationMetadata{Target: target})
	result, _ := anypb.New(response)
	op := &longrunningpb.Operation{Name: fmt.Sprintf("%s/operations/op-%d", region, f.next), Metadata: metadata}
	f.operations[op.Name] = &longrunningpb.Operation{
		Name: op.Name, Done: true, Metadata: metadata,
		Result: &longrunningpb.Operation_Response{Response: result},
	}
	writeMessage(w, op)
}

// failedOperation answers with an operation on target that isn't done yet
// and fails with FAILED_PRECONDITION and message at its first :wait.
func (f *fakeKubernetes) failedOperation(w http.ResponseWriter, target, message string) {
	f.next++
	region := strings.Join(strings.Split(target, "/")[:4], "/")
	metadata, _ := anypb.New(&longrunningv1beta1.OperationMetadata{Target: target})
	op := &longrunningpb.Operation{Name: fmt.Sprintf("%s/operations/op-%d", region, f.next), Metadata: metadata}
	f.operations[op.Name] = &longrunningpb.Operation{
		Name: op.Name, Done: true, Metadata: metadata,
		Result: &longrunningpb.Operation_Error{Error: &statuspb.Status{Code: 9, Message: message}},
	}
	writeMessage(w, op)
}

func (f *fakeKubernetes) wait(w http.ResponseWriter, name string) {
	op, ok := f.operations[name]
	if !ok {
		writeError(w, http.StatusNotFound, "NOT_FOUND", name+" doesn't exist")
		return
	}
	delete(f.operations, name)
	writeMessage(w, op)
}

func (f *fakeKubernetes) createCluster(w http.ResponseWriter, parent string, body []byte) {
	cluster := new(kubernetesv1beta1.Cluster)
	if err := protojson.Unmarshal(body, cluster); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", err.Error())
		return
	}
	if !slices.Contains(kubernetesVersions, cluster.GetKubernetesVersion()) {
		writeError(w, http.StatusBadRequest, "BAD_REQUEST", "kubernetes_version "+cluster.GetKubernetesVersion()+" isn't one the region supports: "+strings.Join(kubernetesVersions, ", "))
		return
	}
	f.next++
	cluster.Name = fmt.Sprintf("%s/clusters/cls-%d", parent, f.next)
	cluster.State = kubernetesv1beta1.Cluster_RUNNING
	cluster.Endpoint = fmt.Sprintf("https://cls-%d.k8s.eu-central1.origincloud.zone:6443", f.next)
	cluster.CertificateAuthority = "-----BEGIN CERTIFICATE-----\nfake\n-----END CERTIFICATE-----\n"
	cluster.CreateTime = timestamppb.New(time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC))
	cluster.Creator = "//iam.origincloudapis.eu/users/u-me"
	f.clusters[cluster.Name] = cluster
	f.operation(w, cluster.Name, cluster)
}

func (f *fakeKubernetes) cluster(w http.ResponseWriter, r *http.Request, name string, body []byte) {
	cluster, ok := f.clusters[name]
	if !ok {
		writeError(w, http.StatusNotFound, "NOT_FOUND", name+" doesn't exist")
		return
	}
	switch r.Method {
	case http.MethodGet:
		f.upgrade(cluster)
		writeMessage(w, cluster)
	case http.MethodPatch:
		update := new(kubernetesv1beta1.Cluster)
		if err := protojson.Unmarshal(body, update); err != nil {
			writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", err.Error())
			return
		}
		for _, field := range strings.Split(r.URL.Query().Get("updateMask"), ",") {
			switch field {
			case "tags":
				cluster.Tags = update.GetTags()
			case "kubernetesVersion":
				if refusal := f.refusedUpgrade(cluster, update.GetKubernetesVersion()); refusal != "" {
					writeError(w, http.StatusBadRequest, "FAILED_PRECONDITION", refusal)
					return
				}
				cluster.KubernetesVersion = update.GetKubernetesVersion()
				cluster.State = kubernetesv1beta1.Cluster_UPDATING
				f.upgrading[name] = 2
			case "endpointAllowList":
				cluster.EndpointAllowList = update.GetEndpointAllowList()
			default:
				writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", field+" can't be updated")
				return
			}
		}
		writeMessage(w, cluster)
	case http.MethodDelete:
		for pool := range f.nodePools {
			if strings.HasPrefix(pool, name+"/") {
				writeError(w, http.StatusBadRequest, "FAILED_PRECONDITION", name+" still has node pools")
				return
			}
		}
		delete(f.clusters, name)
		f.operation(w, name, &emptypb.Empty{})
	default:
		writeError(w, http.StatusMethodNotAllowed, "INVALID_ARGUMENT", r.Method+" "+name+" isn't served")
	}
}

// refusedUpgrade returns why the cluster can't be upgraded to version, ""
// when it can.
func (f *fakeKubernetes) refusedUpgrade(cluster *kubernetesv1beta1.Cluster, version string) string {
	if cluster.GetState() != kubernetesv1beta1.Cluster_RUNNING {
		return cluster.GetName() + " isn't RUNNING"
	}
	current := slices.Index(kubernetesVersions, cluster.GetKubernetesVersion())
	if slices.Index(kubernetesVersions, version) != current+1 {
		return "only the next minor version can follow " + cluster.GetKubernetesVersion()
	}
	for name, pool := range f.nodePools {
		if strings.HasPrefix(name, cluster.GetName()+"/") && pool.GetKubernetesVersion() != cluster.GetKubernetesVersion() {
			return name + " runs an older version"
		}
	}
	return ""
}

// refusedPoolUpgrade returns why the node pool can't be upgraded to
// version, "" when it can.
func (f *fakeKubernetes) refusedPoolUpgrade(pool *kubernetesv1beta1.NodePool, version string) string {
	cluster := f.clusters[pool.GetName()[:strings.Index(pool.GetName(), "/nodePools/")]]
	if cluster.GetState() != kubernetesv1beta1.Cluster_RUNNING {
		return cluster.GetName() + " isn't RUNNING"
	}
	if pool.GetState() != kubernetesv1beta1.NodePool_RUNNING {
		return pool.GetName() + " isn't RUNNING"
	}
	to := slices.Index(kubernetesVersions, version)
	if to != slices.Index(kubernetesVersions, pool.GetKubernetesVersion())+1 || to < 0 {
		return "only the next minor version can follow " + pool.GetKubernetesVersion()
	}
	if to > slices.Index(kubernetesVersions, cluster.GetKubernetesVersion()) {
		return version + " is newer than the cluster's " + cluster.GetKubernetesVersion()
	}
	return ""
}

// upgrade takes an upgrading cluster one read further.
func (f *fakeKubernetes) upgrade(cluster *kubernetesv1beta1.Cluster) {
	left, ok := f.upgrading[cluster.GetName()]
	if !ok {
		return
	}
	if left > 1 {
		f.upgrading[cluster.GetName()] = left - 1
		cluster.StateReason = "a control plane machine is slow to start"
		return
	}
	delete(f.upgrading, cluster.GetName())
	cluster.State, cluster.StateReason = kubernetesv1beta1.Cluster_RUNNING, ""
	if f.upgradeFails {
		cluster.State, cluster.StateReason = kubernetesv1beta1.Cluster_FAILED, "the control plane didn't start"
	}
}

func (f *fakeKubernetes) createNodePool(w http.ResponseWriter, cluster string, body []byte) {
	parent, ok := f.clusters[cluster]
	if !ok {
		writeError(w, http.StatusNotFound, "NOT_FOUND", cluster+" doesn't exist")
		return
	}
	pool := new(kubernetesv1beta1.NodePool)
	if err := protojson.Unmarshal(body, pool); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", err.Error())
		return
	}
	for field, value := range map[string]string{
		"zone":          pool.GetZone(),
		"instance_type": pool.GetInstanceType(),
		"subnet":        pool.GetSubnet(),
	} {
		if !strings.HasPrefix(value, "//") {
			writeError(w, http.StatusBadRequest, "BAD_REQUEST", field+" must be a full resource name, not "+value)
			return
		}
	}
	if pool.GetNodeCount() < 0 {
		writeError(w, http.StatusBadRequest, "BAD_REQUEST", "node_count can't be negative")
		return
	}
	if pool.GetKubernetesVersion() == "" {
		pool.KubernetesVersion = parent.GetKubernetesVersion()
	}
	if pool.GetBootVolumeSizeGib() == 0 {
		pool.BootVolumeSizeGib = 30
	}
	f.next++
	pool.Name = fmt.Sprintf("%s/nodePools/np-%d", cluster, f.next)
	pool.State = kubernetesv1beta1.NodePool_RUNNING
	pool.CreateTime = timestamppb.New(time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC))
	pool.Creator = "//iam.origincloudapis.eu/users/u-me"
	f.nodePools[pool.Name] = pool
	f.operation(w, pool.Name, pool)
}

func (f *fakeKubernetes) nodePool(w http.ResponseWriter, r *http.Request, name string, body []byte) {
	pool, ok := f.nodePools[name]
	if !ok {
		writeError(w, http.StatusNotFound, "NOT_FOUND", name+" doesn't exist")
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeMessage(w, pool)
	case http.MethodPatch:
		update := new(kubernetesv1beta1.NodePool)
		if err := protojson.Unmarshal(body, update); err != nil {
			writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", err.Error())
			return
		}
		for _, field := range strings.Split(r.URL.Query().Get("updateMask"), ",") {
			switch field {
			case "nodeCount":
				pool.NodeCount = update.GetNodeCount()
			case "nodeLabels":
				pool.NodeLabels = update.GetNodeLabels()
			case "tags":
				pool.Tags = update.GetTags()
			case "kubernetesVersion":
				if refusal := f.refusedPoolUpgrade(pool, update.GetKubernetesVersion()); refusal != "" {
					writeError(w, http.StatusBadRequest, "FAILED_PRECONDITION", refusal)
					return
				}
				pool.KubernetesVersion = update.GetKubernetesVersion()
				if f.upgradePauses {
					pool.State = kubernetesv1beta1.NodePool_UPDATING
					pool.StateReason = "node n-2 can't be drained: a PodDisruptionBudget allows no disruption"
					f.failedOperation(w, name, "the upgrade paused: "+pool.StateReason)
					return
				}
			default:
				writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", field+" can't be updated")
				return
			}
		}
		f.operation(w, name, pool)
	case http.MethodDelete:
		delete(f.nodePools, name)
		f.operation(w, name, &emptypb.Empty{})
	default:
		writeError(w, http.StatusMethodNotAllowed, "INVALID_ARGUMENT", r.Method+" "+name+" isn't served")
	}
}
