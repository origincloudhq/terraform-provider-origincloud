package main

import (
	"fmt"
	"slices"
	"strings"

	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// An update wait is for a resource whose update answers with the resource
// while the change is still under way, such as a cluster's Kubernetes
// upgrade: the provider reads it until it leaves the state it has meanwhile.
//
// Nothing in the API marks such a resource, so each is declared here by the
// API's names, and checked against the API when generating: one whose update
// doesn't answer with the resource, or whose state, values or reason are
// missing fails generation. A wait of a package the API doesn't have yet is
// left until it does, as a secret is.
type updateWait struct {
	// resource is the message, such as
	// origincloud.kubernetes.v1beta1.Cluster.
	resource protoreflect.FullName
	// state is its enum field, while the value it has during a change, and
	// until the one it ends in.
	state        protoreflect.Name
	while, until protoreflect.Name
	// reason is the string field that says why a change takes long or
	// failed.
	reason protoreflect.Name
	// doc follows the resource's description.
	doc string
}

var updateWaits = []updateWait{
	{
		resource: "origincloud.kubernetes.v1beta1.Cluster",
		state:    "state",
		while:    "UPDATING",
		until:    "RUNNING",
		reason:   "state_reason",
		doc:      "An upgrade of `kubernetes_version` goes to the next minor version and can't be undone. The control plane is upgraded first, before the node pools. An update waits until the cluster is `RUNNING` again, for up to an hour.",
	},
}

// updateWaitsFound are the waits whose resources were generated.
var updateWaitsFound = map[protoreflect.FullName]bool{}

// A resolved update wait has the fields and values it reads.
type resolvedWait struct {
	updateWait
	stateField, reasonField *protogen.Field
}

// waitOf returns t's declared wait, nil when it has none.
func waitOf(t resourceType) (*resolvedWait, error) {
	i := slices.IndexFunc(updateWaits, func(w updateWait) bool { return w.resource == t.message.Desc.FullName() })
	if i < 0 {
		return nil, nil
	}
	w := updateWaits[i]
	if t.update == nil || t.update.Output != t.message {
		return nil, fmt.Errorf("update wait: %s has no update that answers with it", w.resource)
	}
	state := fieldNamed(t.message, string(w.state))
	if state == nil || state.Enum == nil || state.Desc.IsList() {
		return nil, fmt.Errorf("update wait: %s has no enum field %s", w.resource, w.state)
	}
	for _, value := range []protoreflect.Name{w.while, w.until} {
		if state.Enum.Desc.Values().ByName(value) == nil {
			return nil, fmt.Errorf("update wait: %s's %s has no value %s", w.resource, w.state, value)
		}
	}
	reason := fieldNamed(t.message, string(w.reason))
	if reason == nil || reason.Desc.Kind() != protoreflect.StringKind || reason.Desc.IsList() {
		return nil, fmt.Errorf("update wait: %s has no string field %s", w.resource, w.reason)
	}
	updateWaitsFound[w.resource] = true
	return &resolvedWait{updateWait: w, stateField: state, reasonField: reason}, nil
}

// generateWait writes the spec's Wait.
func generateWait(g *protogen.GeneratedFile, w *resolvedWait, message string) {
	g.P("Wait: &", g.QualifiedGoIdent(frameworkPackage.Ident("Wait")), "[", message, "]{")
	g.P("State: func(p ", message, ") string { return p.Get", w.stateField.GoName, "().String() },")
	g.P("While: ", fmt.Sprintf("%q", w.while), ",")
	g.P("Until: ", fmt.Sprintf("%q", w.until), ",")
	g.P("Reason: func(p ", message, ") string { return p.Get", w.reasonField.GoName, "() },")
	g.P("},")
}

// checkUpdateWaitsFound fails on a wait declared for a resource the API
// doesn't have, or no longer has, in one of the API's packages, those of
// files.
func checkUpdateWaitsFound(files []*protogen.File) error {
	for _, w := range updateWaits {
		published := slices.ContainsFunc(files, func(f *protogen.File) bool {
			return strings.HasPrefix(string(w.resource), string(f.Desc.Package())+".")
		})
		if published && !updateWaitsFound[w.resource] {
			return fmt.Errorf("update wait: no resource type %s", w.resource)
		}
	}
	return nil
}
