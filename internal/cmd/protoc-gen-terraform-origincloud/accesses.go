package main

import (
	"fmt"
	"slices"
	"strings"

	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// An access is a method that reads a resource's secret value, which the
// plain Get never answers with, such as a secret version's payload
// (AccessSecretVersion). The data source that reads the resource by its name
// calls it after the Get, with the name the Get answered with (so that
// `latest` is one version for both calls), and has the value as a sensitive
// attribute. No resource has it: the value is the user's to give the API
// (an addition's input), not something the API chooses.
//
// A name without the resource's collection (`.../secrets/db`, for a
// version) reads its `latest`.
//
// Nothing in the API says which method reads a secret value, so each is
// declared here by the API's names, and checked against the API when
// generating: an access whose resource or method is missing, whose method
// doesn't take a name, or whose answer has no bytes field at the path, fails
// generation.
type access struct {
	// resource is the message, such as origincloud.secretmanager.v1beta1.SecretVersion.
	resource protoreflect.FullName
	// method is the service's, such as AccessSecretVersion.
	method protoreflect.Name
	// path is the bytes field of the method's answer, or of a message field of
	// it, that holds the value.
	path []protoreflect.Name
	// attribute is the data source's sensitive attribute, text: the UTF-8 of
	// the bytes.
	attribute string
	doc       string
}

var accesses = []access{
	{
		resource:  "origincloud.secretmanager.v1beta1.SecretVersion",
		method:    "AccessSecretVersion",
		path:      []protoreflect.Name{"payload", "data"},
		attribute: "payload",
		doc: "The version's value, as text (its bytes read as UTF-8). **Sensitive, and stored in the state** of a configuration that reads it, where anyone who can read the state can read it. " +
			"Reading it needs `secretmanager.secret_version.access` on the secret. A version that isn't `ENABLED` has no payload to read: reading it fails with the API's `CONFLICT`.",
	},
}

// A resolvedAccess is an access resolved against the API.
type resolvedAccess struct {
	access
	method *protogen.Method
	fields []*protogen.Field
}

// accessesFound are the resources whose accesses were generated.
var accessesFound = map[protoreflect.FullName]bool{}

// applyAccess sets t's access, when it is declared one.
func applyAccess(t *resourceType) error {
	for _, d := range accesses {
		if d.resource != t.message.Desc.FullName() {
			continue
		}
		r := &resolvedAccess{access: d}
		for _, m := range t.service.Methods {
			if m.Desc.Name() == d.method {
				r.method = m
			}
		}
		name := t.message.Desc.Name()
		if r.method == nil {
			return fmt.Errorf("access %s: %s has no method %s", name, t.service.Desc.Name(), d.method)
		}
		if t.get == nil {
			return fmt.Errorf("access %s: it has no Get", name)
		}
		if f := fieldNamed(r.method.Input, "name"); f == nil || f.Desc.Kind() != protoreflect.StringKind {
			return fmt.Errorf("access %s: %s's request has no name", name, d.method)
		}
		if operationResult(r.method) != "" {
			return fmt.Errorf("access %s: %s answers with an operation", name, d.method)
		}
		if len(d.path) == 0 || len(d.path) > 2 {
			return fmt.Errorf("access %s: the path is a bytes field of the answer or of a message field of it", name)
		}
		message := r.method.Output
		for i, n := range d.path {
			f := fieldNamed(message, string(n))
			if f == nil {
				return fmt.Errorf("access %s: %s's answer has no field %s", name, d.method, strings.Join(namesOf(d.path[:i+1]), "."))
			}
			r.fields = append(r.fields, f)
			if i < len(d.path)-1 {
				if f.Message == nil || f.Desc.IsList() || f.Desc.IsMap() {
					return fmt.Errorf("access %s: %s isn't a message", name, f.Desc.FullName())
				}
				message = f.Message
			}
		}
		if last := r.fields[len(r.fields)-1]; last.Desc.Kind() != protoreflect.BytesKind || last.Desc.IsList() {
			return fmt.Errorf("access %s: %s isn't a bytes field", name, last.Desc.FullName())
		}
		if len(t.variables) < 2 || t.pattern == "" {
			return fmt.Errorf("access %s: the resource has no collection to default to latest in", name)
		}
		accessesFound[d.resource] = true
		methodsCalled[r.method.Desc.FullName()] = true
		t.access = r
		return nil
	}
	return nil
}

// checkAccessesFound fails on an access declared for a resource the API
// doesn't have, or no longer has, in one of the API's packages, those of
// files.
func checkAccessesFound(files []*protogen.File) error {
	for _, d := range accesses {
		published := slices.ContainsFunc(files, func(f *protogen.File) bool {
			return strings.HasPrefix(string(d.resource), string(f.Desc.Package())+".")
		})
		if published && !accessesFound[d.resource] {
			return fmt.Errorf("access %s: no resource %s", d.resource.Name(), d.resource)
		}
	}
	return nil
}

// accessAttribute is the data source's sensitive attribute for t's access.
func accessAttribute(t resourceType) attribute {
	a := t.access
	return attribute{
		name: a.attribute, goName: camel(a.attribute), kind: "String", computed: true,
		sensitive: true, input: true, doc: a.doc,
	}
}

// generateAccess writes the spec's Access: the method's answer, set on the
// model, after the Get.
func generateAccess(g *protogen.GeneratedFile, t resourceType, model, client string) {
	a := t.access
	ctx := g.QualifiedGoIdent(contextPackage.Ident("Context"))
	coreClient := "*" + g.QualifiedGoIdent(corePackage.Ident("Client"))
	get := "got.Get" + a.fields[0].GoName + "()"
	if len(a.fields) == 2 {
		get += ".Get" + a.fields[1].GoName + "()"
	}
	g.P("Access: func(ctx ", ctx, ", client ", coreClient, ", name string, m *", model, ") error {")
	g.P("got, err := ", client, ".", a.method.GoName, "(ctx, &", g.QualifiedGoIdent(a.method.Input.GoIdent), "{Name: name})")
	g.P("if err != nil {")
	g.P("return err")
	g.P("}")
	g.P("m.", camel(a.attribute), " = ", g.QualifiedGoIdent(typesPackage.Ident("StringValue")), "(string(", get, "))")
	g.P("return nil")
	g.P("},")
}
