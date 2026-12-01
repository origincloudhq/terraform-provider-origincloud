package main

import (
	"fmt"
	"slices"
	"strings"

	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// A rotation is a custom method (AIP-136) that replaces a resource's key
// material in place, such as a VPN connection's RotateVpnConnectionKey, and
// answers with the new material, which a later read never shows again (a
// secret, secrets.go). Terraform has no argument that means "do it now", so
// the resource gets a map of strings that works like the `keepers` of the
// random provider: when it changes, the method is called, in the update,
// and the attributes it renews are planned unknown. The resource isn't
// replaced.
//
// Nothing in the API says which methods are rotations, so each is declared
// here by the API's names, and checked against the API when generating: a
// rotation whose resource, method or attributes are missing, or whose method
// doesn't take the resource's name and answer with the resource or an
// operation on it, fails generation.
type rotation struct {
	// resource is the message, such as origincloud.network.v1beta1.VpnConnection.
	resource protoreflect.FullName
	// attribute is the map, such as "rotation_triggers".
	attribute string
	// method is the method of the service that gets the resource.
	method protoreflect.Name
	// renews are the fields of the resource the method replaces: the
	// secrets it answers with, and what derives from them.
	renews []protoreflect.Name
	doc    string
}

var rotations = []rotation{
	{
		resource:  "origincloud.network.v1beta1.VpnConnection",
		attribute: "rotation_triggers",
		method:    "RotateVpnConnectionKey",
		renews:    []protoreflect.Name{"pre_shared_key", "wireguard_public_key"},
		doc: "Arbitrary values that rotate the connection's key when they change, as `keepers` do for the random provider: " +
			"the update calls the API's key rotation in place, and `pre_shared_key` and, on a WireGuard connection, " +
			"`wireguard_public_key` take the new values. The connection isn't replaced, and its tunnel is down until the far end " +
			"has the new key. Set it the first time to rotate a connection that has none, or whose state was imported. " +
			"Left out, or changed to nothing, the key is left as it is.",
	},
}

// A rotation resolved against the API.
type resolvedRotation struct {
	rotation
	method *protogen.Method
}

// rotationOf returns the rotation declared for t's resource, or nil.
func rotationOf(t resourceType) (*resolvedRotation, error) {
	for _, d := range rotations {
		if d.resource != t.message.Desc.FullName() {
			continue
		}
		r := &resolvedRotation{rotation: d}
		for _, m := range t.service.Methods {
			if m.Desc.Name() == d.method {
				r.method = m
			}
		}
		if r.method == nil {
			return nil, fmt.Errorf("rotation %s: %s has no method %s", d.attribute, t.service.Desc.Name(), d.method)
		}
		answers := operationResult(r.method) == t.message.Desc.FullName() || operationResult(r.method) == "" && r.method.Output == t.message
		if fieldNamed(r.method.Input, "name") == nil || !answers {
			return nil, fmt.Errorf("rotation %s: %s doesn't take a name and answer with the %s or an operation whose result is the %[3]s", d.attribute, d.method, t.message.Desc.Name())
		}
		for _, f := range d.renews {
			if fieldNamed(t.message, string(f)) == nil {
				return nil, fmt.Errorf("rotation %s: %s has no field %s", d.attribute, t.message.Desc.Name(), f)
			}
		}
		rotationsFound[d.resource] = true
		methodsCalled[r.method.Desc.FullName()] = true
		return r, nil
	}
	return nil, nil
}

// rotationsFound are the resources whose rotations were generated.
var rotationsFound = map[protoreflect.FullName]bool{}

// checkRotationsFound fails on a rotation declared for a resource the API
// doesn't have, or no longer has, in one of the API's packages, those of
// files: one of a package the API doesn't have yet is left until it does.
func checkRotationsFound(files []*protogen.File) error {
	for _, d := range rotations {
		published := slices.ContainsFunc(files, func(f *protogen.File) bool {
			return strings.HasPrefix(string(d.resource), string(f.Desc.Package())+".")
		})
		if published && !rotationsFound[d.resource] {
			return fmt.Errorf("rotation %s: no resource %s", d.attribute, d.resource)
		}
	}
	return nil
}

// generateRotation writes the spec's rotation, when the resource has one.
func generateRotation(g *protogen.GeneratedFile, t resourceType, model, message, client string, attrs []attribute) {
	var r *resolvedRotation
	var goName string
	for _, a := range attrs {
		if a.rotation != nil {
			r, goName = a.rotation, a.goName
		}
	}
	if r == nil {
		return
	}
	ctx := g.QualifiedGoIdent(contextPackage.Ident("Context"))
	coreClient := "*" + g.QualifiedGoIdent(corePackage.Ident("Client"))
	g.P("Rotation: &", g.QualifiedGoIdent(frameworkPackage.Ident("Rotation")), "[", model, ", ", message, "]{")
	g.P("Attribute: ", fmt.Sprintf("%q", r.attribute), ",")
	g.P("Triggers: func(m *", model, ") *", g.QualifiedGoIdent(typesPackage.Ident("Map")), " { return &m.", goName, " },")
	var renewed []string
	for _, f := range r.renews {
		renewed = append(renewed, string(f))
	}
	g.P("Renews: []string{", quoted(renewed), "},")
	call := client + "." + r.method.GoName + "(ctx, &" + g.QualifiedGoIdent(r.method.Input.GoIdent) + "{Name: name})"
	if operationResult(r.method) == "" {
		g.P("RotateSync: func(ctx ", ctx, ", client ", coreClient, ", name string) (", message, ", error) {")
	} else {
		g.P("Rotate: func(ctx ", ctx, ", client ", coreClient, ", name string) (*", g.QualifiedGoIdent(corePackage.Ident("Operation")), "[", message, "], error) {")
	}
	g.P("return ", call)
	g.P("},")
	g.P("},")
}
