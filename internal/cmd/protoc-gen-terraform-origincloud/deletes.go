package main

import (
	"fmt"
	"slices"
	"strings"

	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// A delete option is a boolean argument of the resource that only its
// destruction uses: it sets a field of the delete's request, such as a
// secret's `force`, which skips the recovery window. It isn't a field of the
// resource, so the API never answers with it: the state keeps the
// configured value, and the delete reads it from the state, so a change to
// it must be applied before the apply that destroys the resource.
//
// Nothing in the API says which request fields are such options, so each is
// declared here by the API's names, and checked against the API when
// generating: an option whose resource is missing, or whose delete request
// has no such boolean field, fails generation.
type deleteOption struct {
	// resource is the message, such as origincloud.secretmanager.v1beta1.Secret.
	resource protoreflect.FullName
	// attribute is the Terraform attribute, such as "force_delete".
	attribute string
	// field is the boolean field of the delete's request, such as "force".
	field protoreflect.Name
	// frees says that deleting with the option frees the resource's id, which
	// a delete without it keeps taken (AIP-135 soft deletion), so that a
	// plan replacing a resource whose state sets the option may keep the id.
	frees bool
	doc   string
}

var deleteOptions = []deleteOption{
	{
		resource:  "origincloud.secretmanager.v1beta1.Secret",
		attribute: "force_delete",
		field:     "force",
		frees:     true,
		doc: "Whether destroying the secret deletes it and all of its versions at once, with no recovery window, " +
			"which frees its `secret_id` for a new secret. Left out or `false`, destroying it only schedules the deletion: " +
			"the id stays taken, and the API refuses a new secret with it until the recovery window has passed, " +
			"or the secret is restored outside Terraform. Destroying reads this from the state, so apply a change to it " +
			"before the apply that destroys the secret. It needs the permission to force-delete the secret. " +
			"The API never returns it: an imported secret has none.",
	},
}

// A delete option resolved against the API.
type resolvedDeleteOption struct {
	deleteOption
	field *protogen.Field
}

// deleteOptionsOf returns the delete options declared for t's resource.
func deleteOptionsOf(t resourceType) ([]*resolvedDeleteOption, error) {
	var resolved []*resolvedDeleteOption
	for _, d := range deleteOptions {
		if d.resource != t.message.Desc.FullName() {
			continue
		}
		if t.del == nil {
			return nil, fmt.Errorf("delete option %s: %s has no delete method", d.attribute, t.message.Desc.Name())
		}
		field := fieldNamed(t.del.Input, string(d.field))
		if field == nil || field.Desc.Kind() != protoreflect.BoolKind || field.Desc.IsList() || field.Desc.IsMap() {
			return nil, fmt.Errorf("delete option %s: %s has no boolean field %s", d.attribute, t.del.Input.Desc.Name(), d.field)
		}
		resolved = append(resolved, &resolvedDeleteOption{deleteOption: d, field: field})
		deleteOptionsFound[d.resource] = true
	}
	return resolved, nil
}

// deleteOptionsFound are the resources whose delete options were generated.
var deleteOptionsFound = map[protoreflect.FullName]bool{}

// A freed id is a resource whose delete, with no option, frees the id the
// client chose for a new resource in the same parent at once, so that a plan
// replacing it may keep the id. Without a declaration, a deleted resource's
// id is taken for good, or until a delete option frees it.
//
// Nothing in the API says so in a form a generator can read, so each is
// declared here by the API's name, and checked against the API when
// generating: one whose resource is missing, has no id the client chooses or
// no delete, or also has a delete option that frees it, fails generation.
type freedID struct {
	// resource is the message, such as origincloud.objectstorage.v1beta1.Bucket.
	resource protoreflect.FullName
	// why is where the API says so, for whoever reads this list.
	why string
}

var freedIDs = []freedID{
	{
		resource: "origincloud.objectstorage.v1beta1.Bucket",
		why: "DeleteBucket: a deleted bucket's name is held for 30 days, but only from other projects: " +
			"the project that owned it can create a bucket with it again at once.",
	},
}

// freesIDOnDelete says that t's resource is declared a freed id, and fails
// when it can't be one. options are its delete options.
func freesIDOnDelete(t resourceType, options []*resolvedDeleteOption) (bool, error) {
	i := slices.IndexFunc(freedIDs, func(f freedID) bool { return f.resource == t.message.Desc.FullName() })
	if i < 0 {
		return false, nil
	}
	name := t.message.Desc.Name()
	switch {
	case t.idField() == nil:
		return false, fmt.Errorf("freed id: the client doesn't choose %s's id", name)
	case t.del == nil:
		return false, fmt.Errorf("freed id: %s has no delete method", name)
	case slices.ContainsFunc(options, func(o *resolvedDeleteOption) bool { return o.frees }):
		return false, fmt.Errorf("freed id: %s also has a delete option that frees its id", name)
	}
	freedIDsFound[t.message.Desc.FullName()] = true
	return true, nil
}

// freedIDsFound are the resources declared freed ids that were generated.
var freedIDsFound = map[protoreflect.FullName]bool{}

// checkFreedIDsFound fails on a freed id declared for a resource the API
// doesn't have, or no longer has, in one of the API's packages, those of
// files.
func checkFreedIDsFound(files []*protogen.File) error {
	for _, f := range freedIDs {
		published := slices.ContainsFunc(files, func(file *protogen.File) bool {
			return strings.HasPrefix(string(f.resource), string(file.Desc.Package())+".")
		})
		if published && !freedIDsFound[f.resource] {
			return fmt.Errorf("freed id: no resource %s", f.resource)
		}
	}
	return nil
}

// checkDeleteOptionsFound fails on a delete option declared for a resource
// the API doesn't have, or no longer has, in one of the API's packages,
// those of files: one of a package the API doesn't have yet is left until it
// does, as a secret is.
func checkDeleteOptionsFound(files []*protogen.File) error {
	for _, d := range deleteOptions {
		published := slices.ContainsFunc(files, func(f *protogen.File) bool {
			return strings.HasPrefix(string(d.resource), string(f.Desc.Package())+".")
		})
		if published && !deleteOptionsFound[d.resource] {
			return fmt.Errorf("delete option %s: no resource %s", d.attribute, d.resource)
		}
	}
	return nil
}
