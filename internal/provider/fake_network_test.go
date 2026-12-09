package provider

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"cloud.google.com/go/longrunning/autogen/longrunningpb"
	longrunningv1beta1 "go.origincloud.eu/sdk/longrunning/v1beta1"
	networkv1beta1 "go.origincloud.eu/sdk/network/v1beta1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// fakeNetwork serves the network service's REST API from memory, for the
// resources the tests use: VPCs, subnets, internet gateways, route tables
// and their routes and associations, security groups and their rules,
// ACLs and their rules and associations, network interfaces, and floating
// IPs and their associations, VPN gateways, customer gateways and VPN
// connections, whose preshared key only the answer to the create and to a
// key rotation carries, and target groups with their targets.
//
// The targets are read-only, as the API's are: the fake keeps a group's
// targets in step with its selector and the instances the test sets with
// setInstance, whenever a group is created or its selector updated.
//
// Every mutation answers with an operation, named in a zone as the
// operations API declares, a regional resource's in its region's first
// zone. The operation is done, unless pending is set: then it is done by
// the first wait on it. Lists answer one resource per page, oldest first.
//
// It refuses what the API refuses that the tests rely on: a reference to
// a resource that doesn't exist, or to one in another VPC; a security group
// rule without exactly one peer; and deleting a resource while another is
// in it or refers to it, such as a VPC that isn't empty. The attributes the
// API keeps of an association, such as a subnet's ACL or a floating IP's
// network interface, are read from the associations.
type fakeNetwork struct {
	*httptest.Server

	mu         sync.Mutex
	pending    bool
	next       int
	ops        int
	resources  map[string]networkResource
	operations map[string]*longrunningpb.Operation
	// calls are the mutations received, such as "DELETE projects/p/regions/r/vpcs/vpc-1".
	calls []string
	// refused are the deletes refused because the resource was in use.
	refused []string
	// keys are the preshared keys of the VPN connections, by name; keyCount
	// numbers the ones generated.
	keys     map[string]string
	keyCount int
	// instances are the compute instances the target groups select from,
	// by their relative names.
	instances map[string]fakeInstance
}

// fakeInstance is a compute instance as a target group sees it: its tags
// and its network interface in a VPC.
type fakeInstance struct {
	tags             map[string]string
	vpc              string
	networkInterface string
}

// networkResource is a network resource.
type networkResource interface {
	proto.Message
	GetName() string
}

// networkKind is a resource type the fake serves.
type networkKind struct {
	// prefix starts its generated ids, such as "vpc" in vpc-1.
	prefix  string
	new     func() networkResource
	newList func() proto.Message
	// id, when set, is a new resource's id, as an association's is the id
	// of the resource it names.
	id func(networkResource) string
}

// networkKinds are the kinds served, by their pattern's collections.
var networkKinds = map[string]networkKind{
	"projects/regions/vpcs": {
		prefix: "vpc", new: func() networkResource { return new(networkv1beta1.Vpc) },
		newList: func() proto.Message { return new(networkv1beta1.ListVpcsResponse) },
	},
	"projects/zones/subnets": {
		prefix: "subnet", new: func() networkResource { return new(networkv1beta1.Subnet) },
		newList: func() proto.Message { return new(networkv1beta1.ListSubnetsResponse) },
	},
	"projects/regions/internetGateways": {
		prefix: "igw", new: func() networkResource { return new(networkv1beta1.InternetGateway) },
		newList: func() proto.Message { return new(networkv1beta1.ListInternetGatewaysResponse) },
	},
	"projects/regions/routeTables": {
		prefix: "rtb", new: func() networkResource { return new(networkv1beta1.RouteTable) },
		newList: func() proto.Message { return new(networkv1beta1.ListRouteTablesResponse) },
	},
	"projects/regions/routeTables/routes": {
		prefix: "route", new: func() networkResource { return new(networkv1beta1.Route) },
		newList: func() proto.Message { return new(networkv1beta1.ListRoutesResponse) },
	},
	"projects/zones/subnets/routeTableAssociations": {
		new:     func() networkResource { return new(networkv1beta1.RouteTableAssociation) },
		newList: func() proto.Message { return new(networkv1beta1.ListRouteTableAssociationsResponse) },
		id: func(m networkResource) string {
			return path.Base(m.(*networkv1beta1.RouteTableAssociation).GetRouteTable())
		},
	},
	"projects/regions/securityGroups": {
		prefix: "sg", new: func() networkResource { return new(networkv1beta1.SecurityGroup) },
		newList: func() proto.Message { return new(networkv1beta1.ListSecurityGroupsResponse) },
	},
	"projects/regions/securityGroups/rules": {
		prefix: "sgr", new: func() networkResource { return new(networkv1beta1.SecurityGroupRule) },
		newList: func() proto.Message { return new(networkv1beta1.ListSecurityGroupRulesResponse) },
	},
	"projects/regions/acls": {
		prefix: "acl", new: func() networkResource { return new(networkv1beta1.Acl) },
		newList: func() proto.Message { return new(networkv1beta1.ListAclsResponse) },
	},
	"projects/regions/acls/rules": {
		prefix: "aclr", new: func() networkResource { return new(networkv1beta1.AclRule) },
		newList: func() proto.Message { return new(networkv1beta1.ListAclRulesResponse) },
	},
	"projects/zones/subnets/aclAssociations": {
		new:     func() networkResource { return new(networkv1beta1.AclAssociation) },
		newList: func() proto.Message { return new(networkv1beta1.ListAclAssociationsResponse) },
		id:      func(m networkResource) string { return path.Base(m.(*networkv1beta1.AclAssociation).GetAcl()) },
	},
	"projects/zones/networkInterfaces": {
		prefix: "eni", new: func() networkResource { return new(networkv1beta1.NetworkInterface) },
		newList: func() proto.Message { return new(networkv1beta1.ListNetworkInterfacesResponse) },
	},
	"projects/zones/vpnGateways": {
		prefix: "vgw", new: func() networkResource { return new(networkv1beta1.VpnGateway) },
		newList: func() proto.Message { return new(networkv1beta1.ListVpnGatewaysResponse) },
	},
	"projects/regions/customerGateways": {
		prefix: "cgw", new: func() networkResource { return new(networkv1beta1.CustomerGateway) },
		newList: func() proto.Message { return new(networkv1beta1.ListCustomerGatewaysResponse) },
	},
	"projects/zones/vpnConnections": {
		prefix: "vpn", new: func() networkResource { return new(networkv1beta1.VpnConnection) },
		newList: func() proto.Message { return new(networkv1beta1.ListVpnConnectionsResponse) },
	},
	"projects/regions/targetGroups": {
		prefix: "tg", new: func() networkResource { return new(networkv1beta1.TargetGroup) },
		newList: func() proto.Message { return new(networkv1beta1.ListTargetGroupsResponse) },
	},
	"projects/regions/targetGroups/targets": {
		new:     func() networkResource { return new(networkv1beta1.Target) },
		newList: func() proto.Message { return new(networkv1beta1.ListTargetsResponse) },
	},
	"projects/zones/floatingIps": {
		prefix: "fip", new: func() networkResource { return new(networkv1beta1.FloatingIp) },
		newList: func() proto.Message { return new(networkv1beta1.ListFloatingIpsResponse) },
	},
	"projects/zones/floatingIps/associations": {
		new:     func() networkResource { return new(networkv1beta1.FloatingIpAssociation) },
		newList: func() proto.Message { return new(networkv1beta1.ListFloatingIpAssociationsResponse) },
		id: func(m networkResource) string {
			return path.Base(m.(*networkv1beta1.FloatingIpAssociation).GetNetworkInterface())
		},
	},
}

// The time every resource is created at.
var networkCreateTime = time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)

func newFakeNetwork(t *testing.T) *fakeNetwork {
	f := &fakeNetwork{resources: map[string]networkResource{}, keys: map[string]string{}, instances: map[string]fakeInstance{}, operations: map[string]*longrunningpb.Operation{}}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

// setInstance sets the compute instance named name, such as
// "projects/p-1/zones/eu-central1-az1/instances/web-1": its tags, and its
// network interface in vpc. The target groups it matches, by their selector,
// get it as a target when they are next created or updated.
func (f *fakeNetwork) setInstance(name string, tags map[string]string, vpc, networkInterface string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.instances[name] = fakeInstance{tags: tags, vpc: vpc, networkInterface: networkInterface}
}

// selectTargets makes the targets of the group named name the instances
// that carry every pair of its selector, are in its project and have an
// interface in its VPC. A target that stays keeps its creation time; one
// that stops matching is gone at once, as with a deregistration delay of 0.
func (f *fakeNetwork) selectTargets(name string) {
	group := f.resources[name].(*networkv1beta1.TargetGroup)
	project := strings.Split(name, "/")[1]
	want := map[string]string{} // target name to instance name
	for instance, i := range f.instances {
		matches := strings.Split(instance, "/")[1] == project && i.vpc == group.Vpc
		for k, v := range group.TargetSelector {
			matches = matches && i.tags[k] == v
		}
		if matches {
			want[name+"/targets/"+path.Base(i.networkInterface)] = instance
		}
	}
	for target, m := range f.resources {
		if _, ok := m.(*networkv1beta1.Target); ok && path.Dir(path.Dir(target)) == name {
			if _, kept := want[target]; !kept {
				delete(f.resources, target)
			}
		}
	}
	for target, instance := range want {
		if f.resources[target] == nil {
			f.resources[target] = &networkv1beta1.Target{
				Name:             target,
				NetworkInterface: f.instances[instance].networkInterface,
				Instance:         instance,
				Health:           &networkv1beta1.TargetHealth{State: networkv1beta1.TargetHealth_HEALTHY},
				CreateTime:       timestamppb.New(networkCreateTime),
			}
		}
	}
}

func (f *fakeNetwork) mutations() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// networkRefusal is a call the fake refuses, with the API's status.
type networkRefusal struct {
	code    int
	status  string
	message string
}

func (r *networkRefusal) Error() string { return r.message }

func networkInvalid(format string, args ...any) *networkRefusal {
	return &networkRefusal{http.StatusBadRequest, "INVALID_ARGUMENT", fmt.Sprintf(format, args...)}
}

func networkPrecondition(format string, args ...any) *networkRefusal {
	return &networkRefusal{http.StatusBadRequest, "FAILED_PRECONDITION", fmt.Sprintf(format, args...)}
}

func (f *fakeNetwork) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := strings.TrimPrefix(r.URL.Path, "/v1beta1/")
	if r.Method != http.MethodGet {
		f.calls = append(f.calls, r.Method+" "+name)
	}
	body, _ := io.ReadAll(r.Body)
	if op, ok := strings.CutSuffix(name, ":wait"); ok && r.Method == http.MethodPost {
		f.wait(w, op)
		return
	}
	if connection, ok := strings.CutSuffix(name, ":rotateKey"); ok && r.Method == http.MethodPost {
		f.rotateKey(w, connection)
		return
	}
	segments := strings.Split(name, "/")
	var collections []string
	for i := 0; i < len(segments); i += 2 {
		collections = append(collections, segments[i])
	}
	kind, ok := networkKinds[strings.Join(collections, "/")]
	switch {
	case ok && strings.HasSuffix(strings.Join(collections, "/"), "/targets") && r.Method != http.MethodGet:
		writeError(w, http.StatusNotFound, "NOT_FOUND", r.Method+" "+r.URL.Path+" isn't served: targets are read-only")
	case !ok:
		writeError(w, http.StatusNotFound, "NOT_FOUND", r.Method+" "+r.URL.Path+" isn't served")
	case len(segments)%2 == 1 && r.Method == http.MethodGet:
		f.list(w, r, kind, name)
	case len(segments)%2 == 1 && r.Method == http.MethodPost:
		f.create(w, kind, name, body)
	case len(segments)%2 == 0:
		f.resource(w, r, kind, name, body)
	default:
		writeError(w, http.StatusNotFound, "NOT_FOUND", r.Method+" "+r.URL.Path+" isn't served")
	}
}

func (f *fakeNetwork) list(w http.ResponseWriter, r *http.Request, kind networkKind, collection string) {
	prefix := collection + "/"
	items, next := page(f.resources, prefix, r, func(m networkResource) bool {
		return !strings.Contains(strings.TrimPrefix(m.GetName(), prefix), "/")
	})
	list := kind.newList().ProtoReflect()
	fields := list.Descriptor().Fields()
	for i := range fields.Len() {
		field := fields.Get(i)
		switch {
		case field.IsList():
			values := list.Mutable(field).List()
			for _, item := range items {
				values.Append(protoreflect.ValueOfMessage(f.view(item).ProtoReflect()))
			}
		case field.Name() == "next_page_token":
			list.Set(field, protoreflect.ValueOfString(next))
		}
	}
	writeMessage(w, list.Interface())
}

func (f *fakeNetwork) create(w http.ResponseWriter, kind networkKind, collection string, body []byte) {
	m := kind.new()
	if err := protojson.Unmarshal(body, m); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", err.Error())
		return
	}
	mapNetworkReferences(m, relativeName)
	parent := path.Dir(collection)
	if strings.Count(parent, "/") > 3 && f.resources[parent] == nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", parent+" doesn't exist")
		return
	}
	for _, ref := range networkReferences(m) {
		if f.resources[ref] == nil {
			writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", ref+" doesn't exist")
			return
		}
	}
	f.next++
	if err := f.check(parent, m); err != nil {
		writeError(w, err.code, err.status, err.message)
		return
	}
	id := fmt.Sprintf("%s-%d", kind.prefix, f.next)
	if kind.id != nil {
		id = kind.id(m)
	}
	name := collection + "/" + id
	if f.resources[name] != nil {
		writeError(w, http.StatusConflict, "ALREADY_EXISTS", name+" already exists")
		return
	}
	setNetworkField(m, "name", protoreflect.ValueOfString(name))
	setNetworkField(m, "creator", protoreflect.ValueOfString("user:test"))
	setNetworkField(m, "create_time", protoreflect.ValueOfMessage(timestamppb.New(networkCreateTime).ProtoReflect()))
	f.resources[name] = m
	if _, ok := m.(*networkv1beta1.TargetGroup); ok {
		f.selectTargets(name)
	}
	response := f.view(m)
	if connection, ok := m.(*networkv1beta1.VpnConnection); ok {
		// The one answer that carries the preshared key.
		f.keyCount++
		f.keys[name] = fmt.Sprintf("psk-%d", f.keyCount)
		response.(*networkv1beta1.VpnConnection).PreSharedKey = f.keys[name]
		if connection.Type == networkv1beta1.VpnConnection_WIREGUARD {
			connection.WireguardPublicKey = fmt.Sprintf("wgpub-%d", f.keyCount)
			response.(*networkv1beta1.VpnConnection).WireguardPublicKey = connection.WireguardPublicKey
		}
	}
	f.writeOperation(w, name, response)
}

// rotateKey replaces the key material of the VPN connection named name, and
// answers with it: the new preshared key, in this answer only.
func (f *fakeNetwork) rotateKey(w http.ResponseWriter, name string) {
	connection, ok := f.resources[name].(*networkv1beta1.VpnConnection)
	if !ok {
		writeError(w, http.StatusNotFound, "NOT_FOUND", name+" doesn't exist")
		return
	}
	f.keyCount++
	f.keys[name] = fmt.Sprintf("psk-%d", f.keyCount)
	if connection.Type == networkv1beta1.VpnConnection_WIREGUARD {
		connection.WireguardPublicKey = fmt.Sprintf("wgpub-%d", f.keyCount)
	}
	response := f.view(connection).(*networkv1beta1.VpnConnection)
	response.PreSharedKey = f.keys[name]
	f.writeOperation(w, name, response)
}

// networkMutable are the fields an update may name, by their JSON names.
var networkMutable = []string{"targetSelector", "healthCheck", "deregistrationDelay", "tags", "autoAssignPublicIp", "sourceAddressCheck", "displayName", "remotePrefixes", "ipsecProfile"}

func (f *fakeNetwork) resource(w http.ResponseWriter, r *http.Request, kind networkKind, name string, body []byte) {
	m, ok := f.resources[name]
	if !ok {
		writeError(w, http.StatusNotFound, "NOT_FOUND", name+" doesn't exist")
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeMessage(w, f.view(m))
	case http.MethodPatch:
		update := kind.new()
		if err := protojson.Unmarshal(body, update); err != nil {
			writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", err.Error())
			return
		}
		mapNetworkReferences(update, relativeName)
		fields := m.ProtoReflect().Descriptor().Fields()
		mask := strings.Split(r.URL.Query().Get("updateMask"), ",")
		for _, p := range mask {
			if field := fields.ByJSONName(p); field == nil || !slices.Contains(networkMutable, p) {
				writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", p+" can't be updated")
				return
			}
		}
		if group, ok := update.(*networkv1beta1.TargetGroup); ok && slices.Contains(mask, "targetSelector") {
			if n := len(group.TargetSelector); n < 1 || n > 10 {
				writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", fmt.Sprintf("target_selector has %d pairs: it takes 1 to 10", n))
				return
			}
		}
		for _, p := range mask {
			field := fields.ByJSONName(p)
			if update.ProtoReflect().Has(field) {
				m.ProtoReflect().Set(field, update.ProtoReflect().Get(field))
			} else {
				m.ProtoReflect().Clear(field)
			}
		}
		if _, ok := m.(*networkv1beta1.TargetGroup); ok {
			f.selectTargets(name)
		}
		f.writeOperation(w, name, f.view(m))
	case http.MethodDelete:
		if user := f.user(name); user != "" {
			f.refused = append(f.refused, name)
			if strings.Contains(name, "/vpcs/") {
				writeError(w, http.StatusBadRequest, "FAILED_PRECONDITION", name+" isn't empty: "+user+" is in it")
			} else {
				writeError(w, http.StatusBadRequest, "FAILED_PRECONDITION", name+" is in use by "+user)
			}
			return
		}
		for other, m := range f.resources {
			if _, ok := m.(*networkv1beta1.Target); ok && path.Dir(path.Dir(other)) == name {
				delete(f.resources, other) // a group's targets go with it
			}
		}
		delete(f.resources, name)
		f.writeOperation(w, name, &emptypb.Empty{})
	}
}

// user returns the first resource, by name, that is in the one named name
// or refers to it, or "" when none is.
func (f *fakeNetwork) user(name string) string {
	var users []string
	for other, m := range f.resources {
		if _, target := m.(*networkv1beta1.Target); target && strings.HasPrefix(other, name+"/") {
			continue // a target group's own targets don't keep it
		}
		if strings.HasPrefix(other, name+"/") || slices.Contains(networkReferences(m), name) {
			users = append(users, other)
		}
	}
	slices.Sort(users)
	if len(users) == 0 {
		return ""
	}
	return users[0]
}

// check refuses a new resource m in parent as the API would, and sets the
// fields the API chooses.
func (f *fakeNetwork) check(parent string, m networkResource) *networkRefusal {
	switch m := m.(type) {
	case *networkv1beta1.Vpc:
		if m.Ipv4CidrBlock == "" {
			m.Ipv4CidrBlock = "172.16.0.0/16"
		}
		prefix, err := netip.ParsePrefix(m.Ipv4CidrBlock)
		if err != nil || !prefix.Addr().IsPrivate() || !prefix.Addr().Is4() || prefix.Bits() < 16 || prefix.Bits() > 28 || prefix.Masked() != prefix {
			return networkInvalid("ipv4_cidr_block %q isn't a private IPv4 range from /16 to /28", m.Ipv4CidrBlock)
		}
		m.Ipv6CidrBlock = fmt.Sprintf("2001:db8:%x::/56", f.next)
		m.SubnetIpv4PrefixLength = int32(min(prefix.Bits()+4, 28))
	case *networkv1beta1.Subnet:
		if err := networkInRegion(parent, m.Vpc); err != nil {
			return err
		}
		vpc := f.resources[m.Vpc].(*networkv1beta1.Vpc)
		cidr, ok := f.freeSubnetRange(vpc)
		if !ok {
			return networkPrecondition("%s has no room for another subnet", m.Vpc)
		}
		m.Ipv4CidrBlock = cidr.String()
		m.Ipv4Gateway = cidr.Addr().Next().String()
		m.Ipv4DnsServers = []string{m.Ipv4Gateway}
	case *networkv1beta1.InternetGateway:
		if err := networkInRegion(parent, m.Vpc); err != nil {
			return err
		}
		if igw := f.internetGateway(m.Vpc); igw != "" {
			return networkPrecondition("%s already has an internet gateway, %s", m.Vpc, igw)
		}
	case *networkv1beta1.RouteTable:
		if err := networkInRegion(parent, m.Vpc); err != nil {
			return err
		}
		vpc := f.resources[m.Vpc].(*networkv1beta1.Vpc)
		m.LocalRoutes = []string{vpc.Ipv4CidrBlock, vpc.Ipv6CidrBlock}
	case *networkv1beta1.Route:
		if m.GetTarget() == nil {
			return networkInvalid("set exactly one of internet_gateway, nat_gateway and vpn_gateway")
		}
		table := f.resources[parent].(*networkv1beta1.RouteTable)
		if vgw := m.GetVpnGateway(); vgw != "" {
			prefix, err := netip.ParsePrefix(m.Destination)
			vpc := netip.MustParsePrefix(f.resources[table.Vpc].(*networkv1beta1.Vpc).Ipv4CidrBlock)
			switch {
			case err != nil || !prefix.Addr().Is4() || prefix.Bits() == 0 || prefix.Masked() != prefix || prefix.Overlaps(vpc):
				return networkInvalid("destination %q isn't a non-default IPv4 block outside the VPC's range", m.Destination)
			case f.vpcOf(vgw) != table.Vpc:
				return networkInvalid("%s isn't in the route table's VPC", vgw)
			}
			return nil
		}
		if m.Destination != "0.0.0.0/0" && m.Destination != "::/0" {
			return networkInvalid("destination %q isn't a default route", m.Destination)
		}
		if igw := m.GetInternetGateway(); igw != "" && f.vpcOf(igw) != table.Vpc {
			return networkInvalid("%s isn't in the route table's VPC", igw)
		}
	case *networkv1beta1.RouteTableAssociation:
		if f.vpcOf(m.RouteTable) != f.vpcOf(parent) {
			return networkInvalid("%s isn't in the subnet's VPC", m.RouteTable)
		}
		if f.associations(parent, "routeTableAssociations") != nil {
			return networkPrecondition("%s already has a route table association", parent)
		}
	case *networkv1beta1.SecurityGroup:
		return networkInRegion(parent, m.Vpc)
	case *networkv1beta1.SecurityGroupRule:
		if _, same := m.GetPeer().(*networkv1beta1.SecurityGroupRule_SameGroup); m.GetPeer() == nil || same && !m.GetSameGroup() {
			return networkInvalid("set exactly one of cidr_block, peer_security_group and same_group")
		}
		peer := m.GetPeerSecurityGroup()
		if peer == parent {
			return networkInvalid("peer_security_group is the rule's own group: set same_group")
		}
		if peer != "" && f.vpcOf(peer) != f.vpcOf(parent) {
			return networkInvalid("%s isn't in the group's VPC", peer)
		}
		if _, ok := m.GetPeer().(*networkv1beta1.SecurityGroupRule_CidrBlock); ok {
			if _, err := netip.ParsePrefix(m.GetCidrBlock()); err != nil {
				return networkInvalid("cidr_block %q isn't an address range", m.GetCidrBlock())
			}
		}
		return networkPorts(m.FirstPort, m.LastPort)
	case *networkv1beta1.Acl:
		return networkInRegion(parent, m.Vpc)
	case *networkv1beta1.AclRule:
		if m.Priority < 1 {
			return networkInvalid("priority must be at least 1")
		}
		for name, other := range f.resources {
			if rule, ok := other.(*networkv1beta1.AclRule); ok && path.Dir(name) == parent+"/rules" &&
				rule.Direction == m.Direction && rule.Priority == m.Priority {
				return networkInvalid("%s already has priority %d", name, m.Priority)
			}
		}
		if _, err := netip.ParsePrefix(m.CidrBlock); err != nil {
			return networkInvalid("cidr_block %q isn't an address range", m.CidrBlock)
		}
		return networkPorts(m.FirstPort, m.LastPort)
	case *networkv1beta1.AclAssociation:
		if f.vpcOf(m.Acl) != f.vpcOf(parent) {
			return networkInvalid("%s isn't in the subnet's VPC", m.Acl)
		}
		if f.associations(parent, "aclAssociations") != nil {
			return networkPrecondition("%s already has an ACL association", parent)
		}
	case *networkv1beta1.NetworkInterface:
		if path.Dir(path.Dir(m.Subnet)) != parent {
			return networkInvalid("%s isn't in %s", m.Subnet, parent)
		}
		subnet := f.resources[m.Subnet].(*networkv1beta1.Subnet)
		m.Ipv4Address = f.freeAddress(subnet)
		m.State = networkv1beta1.NetworkInterface_AVAILABLE
		if m.SourceAddressCheck == nil {
			m.SourceAddressCheck = proto.Bool(true)
		}
	case *networkv1beta1.TargetGroup:
		if err := networkInRegion(parent, m.Vpc); err != nil {
			return err
		}
		if n := len(m.TargetSelector); n < 1 || n > 10 {
			return networkInvalid("target_selector has %d pairs: it takes 1 to 10", n)
		}
	case *networkv1beta1.FloatingIp:
		m.Address = fmt.Sprintf("203.0.113.%d", f.next)
	case *networkv1beta1.VpnGateway:
		if err := networkInRegion(parent, m.Vpc); err != nil {
			return err
		}
		m.State = networkv1beta1.VpnGateway_ACTIVE
	case *networkv1beta1.CustomerGateway:
		if m.IpAddress == "" && m.WireguardPublicKey == "" {
			return networkInvalid("set ip_address or wireguard_public_key")
		}
	case *networkv1beta1.VpnConnection:
		return f.checkVpnConnection(parent, m)
	case *networkv1beta1.FloatingIpAssociation:
		if path.Dir(path.Dir(m.NetworkInterface)) != path.Dir(path.Dir(parent)) {
			return networkInvalid("%s isn't in the floating IP's zone", m.NetworkInterface)
		}
		if f.associations(parent, "associations") != nil {
			return networkPrecondition("%s is already associated", parent)
		}
		m.PrivateAddress = f.resources[m.NetworkInterface].(*networkv1beta1.NetworkInterface).GetIpv4Address()
	}
	return nil
}

// checkVpnConnection refuses a new VPN connection m in parent as the API
// would, and sets the fields the API chooses.
func (f *fakeNetwork) checkVpnConnection(parent string, m *networkv1beta1.VpnConnection) *networkRefusal {
	gateway := f.resources[m.VpnGateway].(*networkv1beta1.VpnGateway)
	if path.Dir(path.Dir(m.VpnGateway)) != parent {
		return networkInvalid("%s isn't in %s", m.VpnGateway, parent)
	}
	customer, ok := f.resources[m.CustomerGateway].(*networkv1beta1.CustomerGateway)
	if !ok {
		return networkInvalid("%s isn't a customer gateway", m.CustomerGateway)
	}
	project, region := networkLocation(parent)
	if customerProject, customerRegion := networkLocation(customer.Name); customerProject != project || customerRegion != region {
		return networkInvalid("%s isn't in %s's region", customer.Name, parent)
	}
	address, ok := f.resources[m.FloatingIp].(*networkv1beta1.FloatingIp)
	switch {
	case !ok || path.Dir(path.Dir(m.FloatingIp)) != parent:
		return networkInvalid("%s isn't a floating IP of %s", m.FloatingIp, parent)
	case f.associations(address.Name, "associations") != nil:
		return networkInvalid("%s is associated with a network interface", address.Name)
	}
	for _, other := range f.resources {
		if c, ok := other.(*networkv1beta1.VpnConnection); ok {
			if c.FloatingIp == m.FloatingIp {
				return &networkRefusal{http.StatusConflict, "CONFLICT", address.Name + " is held by " + c.Name}
			}
			for _, prefix := range m.RemotePrefixes {
				if f.vpcOf(c.VpnGateway) == f.vpcOf(gateway.Name) && slices.Contains(c.RemotePrefixes, prefix) {
					return networkInvalid("%s is a prefix of %s", prefix, c.Name)
				}
			}
		}
	}
	if len(m.RemotePrefixes) == 0 {
		return networkInvalid("remote_prefixes needs at least one prefix")
	}
	switch {
	case m.Type == networkv1beta1.VpnConnection_IPSEC && customer.IpAddress == "":
		return networkInvalid("an IPSEC connection needs a customer gateway with an ip_address")
	case m.Type == networkv1beta1.VpnConnection_WIREGUARD && customer.WireguardPublicKey == "":
		return networkInvalid("a WIREGUARD connection needs a customer gateway with a wireguard_public_key")
	case m.Type == networkv1beta1.VpnConnection_WIREGUARD && m.IpsecProfile != networkv1beta1.VpnConnection_IPSEC_PROFILE_UNSPECIFIED:
		return networkInvalid("ipsec_profile is for IPSEC connections")
	}
	if m.Type == networkv1beta1.VpnConnection_IPSEC && m.IpsecProfile == networkv1beta1.VpnConnection_IPSEC_PROFILE_UNSPECIFIED {
		m.IpsecProfile = networkv1beta1.VpnConnection_MODERN
	}
	m.TunnelState = networkv1beta1.VpnConnection_DOWN
	if m.Type == networkv1beta1.VpnConnection_WIREGUARD {
		m.WireguardEndpoint = address.Address + ":51820"
	}
	return nil
}

// view returns m as the API answers with it: with the attributes its
// associations and its contents set.
func (f *fakeNetwork) view(m networkResource) networkResource {
	m = f.relativeView(m)
	mapNetworkReferences(m, func(v string) string { return full("network", v) })
	if target, ok := m.(*networkv1beta1.Target); ok {
		target.Instance = full("compute", relativeName(target.Instance))
	}
	return m
}

// relativeView is view with the references relative, as the fake holds them.
func (f *fakeNetwork) relativeView(m networkResource) networkResource {
	m = proto.Clone(m).(networkResource)
	switch m := m.(type) {
	case *networkv1beta1.Vpc:
		m.InternetGateway = f.internetGateway(m.Name)
		prefix := netip.MustParsePrefix(m.Ipv4CidrBlock)
		m.AvailableSubnetCount = int32(1<<(m.SubnetIpv4PrefixLength-int32(prefix.Bits()))) - int32(len(f.inVPC(m.Name, "subnets")))
	case *networkv1beta1.Subnet:
		if a, ok := f.associations(m.Name, "routeTableAssociations").(*networkv1beta1.RouteTableAssociation); ok {
			m.RouteTable = a.RouteTable
		}
		if a, ok := f.associations(m.Name, "aclAssociations").(*networkv1beta1.AclAssociation); ok {
			m.Acl = a.Acl
		}
		interfaces := 0
		for _, other := range f.resources {
			if ni, ok := other.(*networkv1beta1.NetworkInterface); ok && ni.Subnet == m.Name {
				interfaces++
			}
		}
		m.AvailableIpv4AddressCount = int64(1)<<(32-netip.MustParsePrefix(m.Ipv4CidrBlock).Bits()) - 5 - int64(interfaces)
	case *networkv1beta1.VpnConnection:
		m.PreSharedKey = "" // only the create and a rotation answer with it
	case *networkv1beta1.FloatingIp:
		if a, ok := f.associations(m.Name, "associations").(*networkv1beta1.FloatingIpAssociation); ok {
			m.NetworkInterface, m.PrivateAddress = a.NetworkInterface, a.PrivateAddress
		}
	}
	return m
}

// associations returns parent's association in collection, or nil.
func (f *fakeNetwork) associations(parent, collection string) networkResource {
	for name, m := range f.resources {
		if path.Dir(name) == parent+"/"+collection {
			return m
		}
	}
	return nil
}

func (f *fakeNetwork) internetGateway(vpc string) string {
	for name, m := range f.resources {
		if igw, ok := m.(*networkv1beta1.InternetGateway); ok && igw.Vpc == vpc {
			return name
		}
	}
	return ""
}

// vpcOf returns the VPC the resource named name is in: its own vpc field,
// or its parent's.
func (f *fakeNetwork) vpcOf(name string) string {
	for ; strings.Count(name, "/") > 3; name = path.Dir(path.Dir(name)) {
		if m := f.resources[name]; m != nil {
			if field := m.ProtoReflect().Descriptor().Fields().ByName("vpc"); field != nil {
				return m.ProtoReflect().Get(field).String()
			}
		}
	}
	return ""
}

// inVPC returns the resources of collection that are in vpc.
func (f *fakeNetwork) inVPC(vpc, collection string) []networkResource {
	var in []networkResource
	for name, m := range f.resources {
		if path.Base(path.Dir(name)) == collection && f.vpcOf(name) == vpc {
			in = append(in, m)
		}
	}
	return in
}

// freeSubnetRange returns the first of vpc's subnet ranges no subnet has.
func (f *fakeNetwork) freeSubnetRange(vpc *networkv1beta1.Vpc) (netip.Prefix, bool) {
	prefix := netip.MustParsePrefix(vpc.Ipv4CidrBlock)
	used := map[string]bool{}
	for _, m := range f.inVPC(vpc.Name, "subnets") {
		used[m.(*networkv1beta1.Subnet).Ipv4CidrBlock] = true
	}
	start := prefix.Addr().As4()
	base := uint32(start[0])<<24 | uint32(start[1])<<16 | uint32(start[2])<<8 | uint32(start[3])
	size := uint32(1) << (32 - vpc.SubnetIpv4PrefixLength)
	for i := range uint32(1) << (vpc.SubnetIpv4PrefixLength - int32(prefix.Bits())) {
		a := base + i*size
		cidr := netip.PrefixFrom(netip.AddrFrom4([4]byte{byte(a >> 24), byte(a >> 16), byte(a >> 8), byte(a)}), int(vpc.SubnetIpv4PrefixLength))
		if !used[cidr.String()] {
			return cidr, true
		}
	}
	return netip.Prefix{}, false
}

// freeAddress returns the first address of subnet no interface has, after
// the four the subnet keeps.
func (f *fakeNetwork) freeAddress(subnet *networkv1beta1.Subnet) string {
	used := map[string]bool{}
	for _, m := range f.resources {
		if ni, ok := m.(*networkv1beta1.NetworkInterface); ok && ni.Subnet == subnet.Name {
			used[ni.Ipv4Address] = true
		}
	}
	a := netip.MustParsePrefix(subnet.Ipv4CidrBlock).Addr().Next().Next().Next()
	for a = a.Next(); used[a.String()]; a = a.Next() {
	}
	return a.String()
}

// networkInRegion refuses a VPC in another project or region than parent.
func networkInRegion(parent, vpc string) *networkRefusal {
	project, region := networkLocation(parent)
	vpcProject, vpcRegion := networkLocation(vpc)
	if project != vpcProject || region != vpcRegion {
		return networkPrecondition("%s isn't in %s", vpc, parent)
	}
	return nil
}

// networkLocation returns the project and the region the resource named
// name is in, a zonal one's being its zone's.
func networkLocation(name string) (string, string) {
	segments := strings.Split(name, "/")
	if segments[2] == "zones" {
		return segments[1], segments[3][:strings.LastIndex(segments[3], "-")]
	}
	return segments[1], segments[3]
}

// networkPorts refuses a set of ports spelled otherwise than its one spelling.
func networkPorts(first, last int32) *networkRefusal {
	switch {
	case last != 0 && last == first:
		return networkInvalid("first_port %d and last_port %d is first_port %d and last_port 0", first, last, first)
	case last == 65535 && first <= 1:
		return networkInvalid("first_port %d and last_port 65535 is first_port 0 and last_port 0", first)
	case last != 0 && last < first:
		return networkInvalid("last_port %d is below first_port %d", last, first)
	}
	return nil
}

// mapNetworkReferences rewrites the references m's fields hold, other than its
// own name: the API answers them as full names, and the fake holds them
// relative.
func mapNetworkReferences(m proto.Message, rewrite func(string) string) {
	set := map[protoreflect.FieldDescriptor]string{}
	m.ProtoReflect().Range(func(field protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		if field.Kind() == protoreflect.StringKind && !field.IsList() && !field.IsMap() && field.Name() != "name" &&
			strings.HasPrefix(relativeName(v.String()), "projects/") {
			set[field] = rewrite(relativeName(v.String()))
		}
		return true
	})
	for field, v := range set {
		m.ProtoReflect().Set(field, protoreflect.ValueOfString(v))
	}
}

// networkReferences returns the resource names m's fields hold, other than its
// own.
func networkReferences(m proto.Message) []string {
	var refs []string
	m.ProtoReflect().Range(func(field protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		if field.Kind() == protoreflect.StringKind && !field.IsList() && !field.IsMap() &&
			field.Name() != "name" && strings.HasPrefix(relativeName(v.String()), "projects/") {
			refs = append(refs, relativeName(v.String()))
		}
		return true
	})
	return refs
}

// setNetworkField sets m's field named field, when m has one.
func setNetworkField(m proto.Message, field string, v protoreflect.Value) {
	if fd := m.ProtoReflect().Descriptor().Fields().ByName(protoreflect.Name(field)); fd != nil {
		m.ProtoReflect().Set(fd, v)
	}
}

// writeOperation answers with an operation on target whose result is
// response, done unless the fake is pending.
func (f *fakeNetwork) writeOperation(w http.ResponseWriter, target string, response proto.Message) {
	segments := strings.Split(target, "/")
	zone := segments[3]
	if segments[2] == "regions" {
		zone += "-az1"
	}
	f.ops++
	metadata, _ := anypb.New(&longrunningv1beta1.OperationMetadata{Target: target})
	result, _ := anypb.New(response)
	op := &longrunningpb.Operation{
		Name:     "projects/" + segments[1] + "/zones/" + zone + "/operations/op-" + strconv.Itoa(f.ops),
		Metadata: metadata,
		Result:   &longrunningpb.Operation_Response{Response: result},
	}
	f.operations[op.Name] = op
	if !f.pending {
		op.Done = true
		writeMessage(w, op)
		return
	}
	writeMessage(w, &longrunningpb.Operation{Name: op.Name, Metadata: metadata})
	op.Done = true
}

// wait answers with the operation named name, done.
func (f *fakeNetwork) wait(w http.ResponseWriter, name string) {
	op, ok := f.operations[name]
	if !ok {
		writeError(w, http.StatusNotFound, "NOT_FOUND", name+" doesn't exist")
		return
	}
	writeMessage(w, op)
}
