package main

import (
	"fmt"
	"slices"
	"strings"

	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// A type not exposed is a resource type of the API that Terraform gets no
// resource or data source for, such as an instance's user data: a read that
// needs a permission of its own, which an instance's resource makes where
// it needs it, rather than a data source that would put the value in the
// state of every configuration that reads it.
//
// Nothing in the API marks such a type, so each is declared here by the
// API's name, with the reason. Its methods are called by no generated code
// of its own: they are declared not managed (methods.go), or, as the
// instance's user data, called by a resource's user input (userdata.go).
// Each declaration is
// checked against the API when generating: one whose type is missing fails
// generation. A declaration of a package the API doesn't have yet is left
// until it does, as a secret is, and so is one marked ahead of the API, of
// a type it doesn't have yet.
type notExposed struct {
	// resource is the message, such as
	// origincloud.compute.v1beta1.InstanceUserData.
	resource protoreflect.FullName
	// reason says why Terraform has no resource or data source for it.
	reason string
	// ahead marks a declaration made before the API has the type, so that
	// the API change can pass this check, as for a method not managed
	// (methods.go): while no service has the type it is skipped, once it
	// has, it is checked like any other. An unmarked declaration of a
	// missing type fails. Remove the mark when the provider is regenerated
	// against an API that has it.
	ahead bool
}

var typesNotExposed = []notExposed{
	{"origincloud.compute.v1beta1.InstanceUserData", "only a permission of its own reads it, which origincloud_compute_instance uses where it needs the value, rather than a data source that puts it in the state of every configuration that reads it", false},
	{"origincloud.compute.v1beta1.InstanceSerialOutput", "what a guest wrote to its serial port, which can hold secrets: only a permission of its own reads it, and it changes at every read; read it with the CLI or the API", true},
	{"origincloud.objectstorage.v1beta1.BucketVersioning", "a bucket's versioning, which no resource manages yet; read it with the CLI or the API", true},
}

// notExposedFound are the types not exposed that the API has.
var notExposedFound = map[protoreflect.FullName]bool{}

// isNotExposed says that the type of message is declared not exposed.
func isNotExposed(message *protogen.Message) bool {
	name := message.Desc.FullName()
	if !slices.ContainsFunc(typesNotExposed, func(n notExposed) bool { return n.resource == name }) {
		return false
	}
	notExposedFound[name] = true
	return true
}

// checkNotExposedFound fails on a type declared not exposed that the API
// doesn't have, or no longer has, in one of the API's packages, those of
// files.
func checkNotExposedFound(files []*protogen.File) error {
	for _, n := range typesNotExposed {
		published := slices.ContainsFunc(files, func(f *protogen.File) bool {
			return strings.HasPrefix(string(n.resource), string(f.Desc.Package())+".")
		})
		if published && !notExposedFound[n.resource] && !n.ahead {
			return fmt.Errorf("not exposed: no resource type %s", n.resource)
		}
	}
	return nil
}
