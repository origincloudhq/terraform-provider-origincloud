package main

import (
	"fmt"
	"slices"
	"strings"

	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// An addition is a resource type that a custom method (AIP-136) adds to its
// parent and another destroys, rather than the standard Create and Delete: a
// secret's version, added by AddSecretVersion, which takes the payload, and
// named by the API, in the order the versions are added. The resource has no
// update, and its only change in place is a toggle.
//
// Nothing in the API says which methods are a resource's create and delete,
// so each addition is declared here by the API's names, and checked against
// the API when generating: an addition whose resource or methods are
// missing, whose add doesn't take the resource's parent, or whose methods
// don't answer with the resource (or an operation on it), fails generation.
type addition struct {
	// resource is the message, such as origincloud.secretmanager.v1beta1.SecretVersion.
	resource protoreflect.FullName
	// add and destroy are the methods of the service that gets the resource:
	// add takes the parent, the inputs and answers with the resource; destroy
	// takes its name.
	add, destroy protoreflect.Name
	// number is the attribute holding the last segment of the resource's
	// name, a number, such as the version's number.
	number    string
	numberDoc string
	inputs    []additionInput
}

// An additionInput is a field of the add's request that isn't one of the
// resource's, such as a secret version's payload, which the API never
// answers with: the attribute that sets it is kept in the state, and a
// write-only one beside it, which isn't (Terraform 1.11 and later).
//
// The field is a bytes field, set from the attribute's string as its UTF-8
// bytes, or a message holding one: path names the field in the request, and
// the field of that message.
type additionInput struct {
	path []protoreflect.Name
	// attribute is the argument that is kept in the state, sensitive;
	// writeOnly the one that never reaches the plan or the state, and version
	// the one whose change replaces the resource, as the value written can't
	// be compared. Exactly one of attribute and writeOnly is set.
	attribute, writeOnly, version string
	doc, writeOnlyDoc, versionDoc string
}

var additions = []addition{
	{
		resource:  "origincloud.secretmanager.v1beta1.SecretVersion",
		add:       "AddSecretVersion",
		destroy:   "DestroySecretVersion",
		number:    "version",
		numberDoc: "The version's number, the last segment of its `name`, numbered from 1 in the order the versions were added.",
		inputs: []additionInput{{
			path:      []protoreflect.Name{"payload", "data"},
			attribute: "payload",
			writeOnly: "payload_wo",
			version:   "payload_wo_version",
			doc: "The version's value, at most 64 KiB, as text: its UTF-8 bytes. **It is stored in the state**, in plain text, " +
				"where anyone who can read the state can read it, so prefer `payload_wo`. Exactly one of `payload` and `payload_wo` is set. " +
				"The API never returns it: an imported version has none, which the first plan shows as a change.",
			writeOnlyDoc: "The version's value, at most 64 KiB, as text: its UTF-8 bytes, as a write-only argument: it is sent to the API " +
				"and is never in the plan or the state, so Terraform can't tell whether it changed: change `payload_wo_version` to add a new version " +
				"with the value. Needs Terraform 1.11 or later (OpenTofu 1.11 or later). Exactly one of `payload` and `payload_wo` is set.",
			versionDoc: "Any number that, when changed, adds a new version with the current `payload_wo`: the replacement of this resource. " +
				"A version is immutable, so the old one is destroyed and the new one added, which makes it the secret's newest.",
		}},
	},
}

// An addition resolved against the API.
type resolvedAddition struct {
	addition
	add, destroy *protogen.Method
	inputs       []resolvedInput
}

type resolvedInput struct {
	additionInput
	// fields are the request's field for path[0], and, when path has a second
	// name, that message's field.
	fields []*protogen.Field
}

// additionOf returns the addition declared for t's resource, nil without one.
func additionOf(t resourceType) (*resolvedAddition, error) {
	for _, d := range additions {
		if d.resource != t.message.Desc.FullName() {
			continue
		}
		r := &resolvedAddition{addition: d}
		for _, m := range t.service.Methods {
			switch m.Desc.Name() {
			case d.add:
				r.add = m
			case d.destroy:
				r.destroy = m
			}
		}
		if r.add == nil || r.destroy == nil {
			return nil, fmt.Errorf("addition %s: %s has no method %s or %s", t.message.Desc.Name(), t.service.Desc.Name(), d.add, d.destroy)
		}
		for _, m := range []*protogen.Method{r.add, r.destroy} {
			if result := operationResult(m); result != "" && result != t.message.Desc.FullName() || result == "" && m.Output != t.message {
				return nil, fmt.Errorf("addition %s: %s answers with neither the %[1]s nor an operation whose result is the %[1]s", t.message.Desc.Name(), m.Desc.Name())
			}
		}
		if fieldNamed(r.add.Input, "parent") == nil {
			return nil, fmt.Errorf("addition %s: %s's request has no parent", t.message.Desc.Name(), d.add)
		}
		if fieldNamed(r.destroy.Input, "name") == nil {
			return nil, fmt.Errorf("addition %s: %s's request has no name", t.message.Desc.Name(), d.destroy)
		}
		if t.update != nil {
			return nil, fmt.Errorf("addition %s: it has an update, which isn't supported", t.message.Desc.Name())
		}
		if t.create != nil || t.del != nil {
			return nil, fmt.Errorf("addition %s: the service has its standard create or delete too", t.message.Desc.Name())
		}
		for _, in := range d.inputs {
			resolved := resolvedInput{additionInput: in}
			message := r.add.Input
			for i, name := range in.path {
				f := fieldNamed(message, string(name))
				if f == nil {
					return nil, fmt.Errorf("addition %s: %s's request has no field %s", t.message.Desc.Name(), d.add, strings.Join(namesOf(in.path[:i+1]), "."))
				}
				resolved.fields = append(resolved.fields, f)
				if i < len(in.path)-1 {
					if f.Message == nil || f.Desc.IsList() || f.Desc.IsMap() {
						return nil, fmt.Errorf("addition %s: %s isn't a message", t.message.Desc.Name(), f.Desc.FullName())
					}
					message = f.Message
				}
			}
			if len(in.path) > 2 || len(in.path) == 0 {
				return nil, fmt.Errorf("addition %s: an input's path is a bytes field of the request or of a message field", t.message.Desc.Name())
			}
			if last := resolved.fields[len(resolved.fields)-1]; last.Desc.Kind() != protoreflect.BytesKind || last.Desc.IsList() {
				return nil, fmt.Errorf("addition %s: %s isn't a bytes field", t.message.Desc.Name(), last.Desc.FullName())
			}
			r.inputs = append(r.inputs, resolved)
		}
		additionsFound[d.resource] = true
		methodsCalled[r.add.Desc.FullName()] = true
		methodsCalled[r.destroy.Desc.FullName()] = true
		return r, nil
	}
	return nil, nil
}

func namesOf(path []protoreflect.Name) []string {
	names := make([]string, len(path))
	for i, n := range path {
		names[i] = string(n)
	}
	return names
}

// applyAddition makes t, whose service has no standard create and delete for
// it, an addition when it is declared one: its create and delete are the
// declared methods.
func applyAddition(t *resourceType) error {
	r, err := additionOf(*t)
	if err != nil || r == nil {
		return err
	}
	t.addition = r
	t.create, t.del = r.add, r.destroy
	return nil
}

// additionsFound are the resources whose additions were generated.
var additionsFound = map[protoreflect.FullName]bool{}

// checkAdditionsFound fails on an addition declared for a resource the API
// doesn't have, or no longer has, in one of the API's packages, those of
// files.
func checkAdditionsFound(files []*protogen.File) error {
	for _, d := range additions {
		published := slices.ContainsFunc(files, func(f *protogen.File) bool {
			return strings.HasPrefix(string(d.resource), string(f.Desc.Package())+".")
		})
		if published && !additionsFound[d.resource] {
			return fmt.Errorf("addition %s: no resource %s", d.resource.Name(), d.resource)
		}
	}
	return nil
}

// additionAttributes returns the attributes of t's addition that aren't
// fields of the resource: the number, and the inputs.
func additionAttributes(t resourceType) []attribute {
	r := t.addition
	var attrs []attribute
	if r.number != "" {
		attrs = append(attrs, attribute{
			name: r.number, goName: camel(r.number), kind: "Int64", computed: true, keep: true,
			nameValue: len(t.variables) - 1, number: true, doc: r.numberDoc,
		})
	}
	for _, in := range r.inputs {
		attrs = append(attrs,
			// Kept in the state: the API never answers with it, and a change of
			// it replaces the version, which can't be changed.
			attribute{
				name: in.attribute, goName: camel(in.attribute), kind: "String", optional: true, replace: true,
				sensitive: true, input: true, doc: in.doc + " Changing it replaces the " + words(t.singular) + ".",
				validators: []func(c conv) string{func(c conv) string {
					return c.framework("ExactlyOne") + "(" + quoted([]string{in.attribute, in.writeOnly}) + ")"
				}},
			},
			attribute{
				name: in.writeOnly, goName: camel(in.writeOnly), kind: "String", optional: true,
				sensitive: true, writeOnly: true, input: true, doc: in.writeOnlyDoc,
			},
			attribute{
				name: in.version, goName: camel(in.version), kind: "Int64", optional: true, replace: true,
				input: true, doc: in.versionDoc + " Changing it replaces the " + words(t.singular) + ".",
			},
		)
	}
	return attrs
}

// generateAdd writes the spec's create, the add method, whose request takes
// the parent and the inputs, with the write-only ones as the framework has
// copied them from the configuration into the plan.
func generateAdd(g *protogen.GeneratedFile, t resourceType, model, message, client string) error {
	r := t.addition
	ctx := g.QualifiedGoIdent(contextPackage.Ident("Context"))
	coreClient := "*" + g.QualifiedGoIdent(corePackage.Ident("Client"))
	request := g.QualifiedGoIdent(r.add.Input.GoIdent)
	if operationResult(r.add) != "" {
		g.P("Create: func(ctx ", ctx, ", client ", coreClient, ", plan *", model, ") (*", g.QualifiedGoIdent(corePackage.Ident("Operation")), "[", message, "], error) {")
	} else {
		g.P("CreateSync: func(ctx ", ctx, ", client ", coreClient, ", plan *", model, ") (", message, ", error) {")
	}
	for _, in := range r.inputs {
		g.P(lowerFirst(camel(in.attribute)), " := plan.", camel(in.attribute))
		g.P("if ", lowerFirst(camel(in.attribute)), ".IsNull() {")
		g.P(lowerFirst(camel(in.attribute)), " = plan.", camel(in.writeOnly))
		g.P("}")
	}
	g.P("return ", client, ".", r.add.GoName, "(ctx, &", request, "{")
	g.P("Parent: ", parentExpression(g, t, "plan"), ",")
	for _, in := range r.inputs {
		value := "[]byte(" + lowerFirst(camel(in.attribute)) + ".ValueString())"
		if len(in.fields) == 1 {
			g.P(in.fields[0].GoName, ": ", value, ",")
			continue
		}
		g.P(in.fields[0].GoName, ": &", g.QualifiedGoIdent(in.fields[0].Message.GoIdent), "{", in.fields[1].GoName, ": ", value, "},")
	}
	g.P("})")
	g.P("},")
	// The write-only values come from the configuration, not the plan.
	g.P("WriteOnly: []", g.QualifiedGoIdent(frameworkPackage.Ident("WriteOnly")), "[", model, "]{")
	for _, in := range r.inputs {
		g.P("{Attribute: ", fmt.Sprintf("%q", in.writeOnly), ", Value: func(m *", model, ") *", g.QualifiedGoIdent(typesPackage.Ident("String")), " { return &m.", camel(in.writeOnly), " }},")
	}
	g.P("},")
	return nil
}
