package main

import (
	"fmt"
	"slices"
	"strings"

	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// A chosen value is a mutable OPTIONAL field the API chooses when it is left
// out, such as a node pool's Kubernetes version, which is then its
// cluster's. It is optional and computed: left out, it keeps the value the
// API chose.
//
// Nothing in the API marks such a field, which looks like any other mutable
// OPTIONAL one, left null, so each is declared here by the API's names, and
// checked against the API when generating: one whose resource or field is
// missing fails generation, as does one that isn't such a string. A chosen
// value of a package the API doesn't have yet is left until it does, as a
// secret is.
type chosenValue struct {
	// resource is the message, such as
	// origincloud.kubernetes.v1beta1.NodePool.
	resource protoreflect.FullName
	field    protoreflect.Name
	// doc follows the field's description.
	doc string
}

var chosenValues = []chosenValue{
	{
		resource: "origincloud.kubernetes.v1beta1.NodePool",
		field:    "kubernetes_version",
		doc:      "An upgrade can't be undone and runs one extra node meanwhile. An update waits for it; one that pauses fails the apply with the API's message, which names the node and the cause, while the pool stays `UPDATING` with the new version until it is done. When the cluster is upgraded in the same apply, it is upgraded first and is `RUNNING` before the node pool is.",
	},
}

// chosenValuesFound are the chosen values whose fields were generated.
var chosenValuesFound = map[protoreflect.FullName]bool{}

// applyChosenValue makes a, a resource's top-level attribute, optional and
// computed when it is declared chosen.
func applyChosenValue(t resourceType, a *attribute, forResource bool) error {
	if a.field == nil || !forResource {
		return nil
	}
	i := slices.IndexFunc(chosenValues, func(c chosenValue) bool {
		return c.resource == t.message.Desc.FullName() && c.field == a.field.Desc.Name()
	})
	if i < 0 {
		return nil
	}
	v := chosenValues[i]
	if a.kind != "String" || !a.optional || a.computed || !a.updatable {
		return fmt.Errorf("chosen value %s: the field isn't a mutable OPTIONAL string the plugin leaves null", v.field)
	}
	chosenValuesFound[v.resource+"."+protoreflect.FullName(v.field)] = true
	a.computed, a.keep = true, true
	a.doc = strings.TrimSpace(a.doc + " Left out, it keeps its current value. " + v.doc)
	return nil
}

// checkChosenValuesFound fails on a chosen value declared for a field the
// API doesn't have, or no longer has, in one of the API's packages, those of
// files.
func checkChosenValuesFound(files []*protogen.File) error {
	for _, v := range chosenValues {
		published := slices.ContainsFunc(files, func(f *protogen.File) bool {
			return strings.HasPrefix(string(v.resource), string(f.Desc.Package())+".")
		})
		if published && !chosenValuesFound[v.resource+"."+protoreflect.FullName(v.field)] {
			return fmt.Errorf("chosen value %s: no field %s.%s", v.field, v.resource, v.field)
		}
	}
	return nil
}
