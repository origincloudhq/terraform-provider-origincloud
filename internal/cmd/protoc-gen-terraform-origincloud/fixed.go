package main

import (
	"fmt"
	"slices"
	"strings"

	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// A fixed value is a field the API sets itself while the resource holds a
// member of a oneof, whatever the request says, such as a record set's TTL
// when it is an alias to a load balancer. Its attribute keeps the value the
// plan or the state holds while the resource holds that member, as the
// API's answer would contradict a configured one. An update that leaves the
// member sends the value again, changed or not, as the API doesn't have it.
//
// Nothing in the API marks such a field, so each is declared here by the
// API's names, and checked against the API when generating: one whose
// resource, field or member is missing fails generation, as does one whose
// field isn't an optional and computed attribute an update can change. A
// fixed value of a package the API doesn't have yet is left until it does,
// as a secret is.
type fixedValue struct {
	// resource is the message, such as origincloud.dns.v1beta1.RecordSet.
	resource protoreflect.FullName
	field    protoreflect.Name
	// when is the path from the resource to the oneof's member, such as
	// alias.network_load_balancer.
	when string
	// doc follows the attribute's description.
	doc string
}

var fixedValues = []fixedValue{
	{
		resource: "origincloud.dns.v1beta1.RecordSet",
		field:    "ttl",
		when:     "alias.network_load_balancer",
		doc:      "With `alias.network_load_balancer`, the API holds 60 seconds, whatever is set here: the resource keeps the value set here, or the one it had, and sends it when the record set stops following the load balancer.",
	},
}

// fixedValuesFound are the fixed values whose fields were generated.
var fixedValuesFound = map[fixedValue]bool{}

// A resolved fixed value has the path to the oneof's member.
type resolvedFixedValue struct {
	fixedValue
	path []*protogen.Field
}

// applyFixedValue makes a, a resource's top-level attribute, keep its value
// when it is declared fixed.
func applyFixedValue(t resourceType, a *attribute, forResource bool) error {
	if a.field == nil || !forResource {
		return nil
	}
	i := slices.IndexFunc(fixedValues, func(v fixedValue) bool {
		return v.resource == t.message.Desc.FullName() && v.field == a.field.Desc.Name()
	})
	if i < 0 {
		return nil
	}
	v := fixedValues[i]
	if !a.computed || a.computedOnly() || !a.updatable {
		return fmt.Errorf("fixed value %s: the field isn't an optional and computed attribute an update can change", v.field)
	}
	resolved := &resolvedFixedValue{fixedValue: v}
	message := t.message
	for _, name := range strings.Split(v.when, ".") {
		var field *protogen.Field
		if message != nil {
			field = fieldNamed(message, name)
		}
		if field == nil {
			return fmt.Errorf("fixed value %s: no field %s.%s", v.field, v.resource, v.when)
		}
		resolved.path = append(resolved.path, field)
		message = field.Message
	}
	if member := resolved.path[len(resolved.path)-1]; member.Oneof == nil || member.Oneof.Desc.IsSynthetic() {
		return fmt.Errorf("fixed value %s: %s isn't a member of a oneof", v.field, v.when)
	}
	fixedValuesFound[v] = true
	a.fixed = resolved
	a.doc = strings.TrimSpace(a.doc + " " + v.doc)
	return nil
}

// held is the Go expression that says that the resource p holds the member.
func (v *resolvedFixedValue) held(g *protogen.GeneratedFile, p string) string {
	member := v.path[len(v.path)-1]
	for _, field := range v.path[:len(v.path)-1] {
		p += ".Get" + field.GoName + "()"
	}
	return g.QualifiedGoIdent(frameworkPackage.Ident("Is")) + "[*" + g.QualifiedGoIdent(member.GoIdent) + "](" + p + ".Get" + member.Oneof.GoName + "())"
}

// checkFixedValuesFound fails on a fixed value declared for a field the API
// doesn't have, or no longer has, in one of the API's packages, those of
// files.
func checkFixedValuesFound(files []*protogen.File) error {
	for _, v := range fixedValues {
		published := slices.ContainsFunc(files, func(f *protogen.File) bool {
			return strings.HasPrefix(string(v.resource), string(f.Desc.Package())+".")
		})
		if published && !fixedValuesFound[v] {
			return fmt.Errorf("fixed value %s: no field %s.%s", v.field, v.resource, v.field)
		}
	}
	return nil
}
