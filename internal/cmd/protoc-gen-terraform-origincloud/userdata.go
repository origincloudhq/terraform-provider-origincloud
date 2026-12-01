package main

import (
	"fmt"
	"slices"
	"strings"

	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// A user input is a bytes field of a launch's recipe that no answer
// returns, such as an instance's user data (the field of the launch's
// data, the recipe), and that two methods of their own read and change on
// the resource: it is two attributes (bytes.go) of the resource itself,
// sent in the recipe when the resource is launched. A change replaces the
// resource, unless it is in the state the API allows the change in: then
// the change method sets it in place. The read method needs a permission of
// its own, so it is called only when the resource is imported, the one
// time the state doesn't hold the value.
//
// Nothing in the API says so, so each is declared here by the API's names,
// and checked against the API when generating: one whose methods, fields or
// state are missing fails generation, as does one whose resource isn't a
// launch. A declaration of a package the API doesn't have yet is left until
// it does, as a secret is.
type userInput struct {
	// resource is the message, such as origincloud.compute.v1beta1.Instance.
	resource protoreflect.FullName
	// field is the bytes field of the launch's data, of the get's answer
	// and of the set's request, and the name of both attributes' first,
	// such as user_data.
	field protoreflect.Name
	// get and set are the methods of the resource's service. Their request
	// names the input, which is the resource's name followed by suffix.
	get, set protoreflect.Name
	suffix   string
	// stateField is the resource's enum field that says whether the set is
	// allowed, and inPlace the value of it that does.
	stateField, inPlace protoreflect.Name
	// singular names it in messages.
	singular string
}

var userInputs = []userInput{
	{
		resource:   "origincloud.compute.v1beta1.Instance",
		field:      "user_data",
		get:        "GetInstanceUserData",
		set:        "SetInstanceUserData",
		suffix:     "/userData",
		stateField: "state",
		inPlace:    "STOPPED",
		singular:   "user data",
	},
}

// A resolved user input has its methods and the recipe's field.
type resolvedUserInput struct {
	userInput
	get, set *protogen.Method
	// recipe is the bytes field of the launch's data.
	recipe *protogen.Field
	// state is the enum value that allows the set.
	state *protogen.Enum
}

// userInputsFound are the resources whose user input was generated.
var userInputsFound = map[protoreflect.FullName]bool{}

// applyUserInput finds t's declared user input, if it has one, and checks
// it against the API.
func applyUserInput(t *resourceType) error {
	i := slices.IndexFunc(userInputs, func(u userInput) bool { return u.resource == t.message.Desc.FullName() })
	if i < 0 {
		return nil
	}
	u := userInputs[i]
	name := t.message.Desc.Name()
	if t.launch == nil {
		return fmt.Errorf("user input: the %s isn't a launch", name)
	}
	r := &resolvedUserInput{userInput: u}
	for _, m := range t.service.Methods {
		switch m.Desc.Name() {
		case u.get:
			r.get = m
		case u.set:
			r.set = m
		}
	}
	if r.get == nil || r.set == nil {
		return fmt.Errorf("user input: the service has no %s or %s", u.get, u.set)
	}
	bytesField := func(m *protogen.Message, where string) (*protogen.Field, error) {
		f := fieldNamed(m, string(u.field))
		if f == nil || f.Desc.Kind() != protoreflect.BytesKind || f.Desc.IsList() {
			return nil, fmt.Errorf("user input: %s has no bytes field %s", where, u.field)
		}
		return f, nil
	}
	if _, err := bytesField(r.get.Output, string(r.get.Output.Desc.Name())); err != nil {
		return err
	}
	if _, err := bytesField(r.set.Input, string(r.set.Input.Desc.Name())); err != nil {
		return err
	}
	data := fieldNamed(r.set.Input, "name")
	if data == nil || fieldNamed(r.get.Input, "name") == nil {
		return fmt.Errorf("user input: %s and %s must take a name", u.get, u.set)
	}
	if operationResult(r.set) != t.message.Desc.FullName() {
		return fmt.Errorf("user input: %s doesn't answer with an operation whose result is the %s", u.set, name)
	}
	launchData := fieldNamed(t.launch.method.Input, string(t.launch.data))
	if launchData == nil || launchData.Message == nil {
		return fmt.Errorf("user input: the launch has no message %s", t.launch.data)
	}
	recipe, err := bytesField(launchData.Message, string(launchData.Message.Desc.Name()))
	if err != nil {
		return err
	}
	r.recipe = recipe
	state := fieldNamed(t.message, string(u.stateField))
	if state == nil || state.Enum == nil || state.Desc.IsList() || state.Enum.Desc.Values().ByName(u.inPlace) == nil {
		return fmt.Errorf("user input: the %s has no enum field %s with the value %s", name, u.stateField, u.inPlace)
	}
	r.state = state.Enum
	if !strings.HasPrefix(u.suffix, "/") {
		return fmt.Errorf("user input: the suffix %q isn't a segment", u.suffix)
	}
	userInputsFound[u.resource] = true
	methodsCalled[r.get.Desc.FullName()] = true
	methodsCalled[r.set.Desc.FullName()] = true
	t.userInput = r
	return nil
}

// userInputAttributes returns the two attributes of t's user input, which
// aren't fields of the resource.
func userInputAttributes(t resourceType) ([]attribute, error) {
	r := t.userInput
	attrs, err := bytesAttributes(scope{t: t, forResource: true, nested: true}, r.recipe)
	if err != nil {
		return nil, fmt.Errorf("user input %s: %w", r.field, err)
	}
	text, encoded := string(r.field), string(r.field)+"_base64"
	for i := range attrs {
		a := &attrs[i]
		// Not a field of the resource: no answer returns it, so the state
		// keeps what the plan set. A change replaces the resource, unless
		// it is in the state that allows the set.
		a.field, a.input = nil, true
		a.keep, a.replace, a.updatable = false, false, false
		a.modifiers = append(a.modifiers, func(c conv) string {
			return c.framework("BytesReplaceUnlessIn") + "(" + fmt.Sprintf("%q, %q, %q, %q", text, encoded, string(r.stateField), string(r.inPlace)) + ")"
		})
		// Imported, it is read when the caller may.
		a.doc = strings.Replace(a.doc, "and an imported "+words(t.singular)+" has none.",
			fmt.Sprintf("and an imported %s has it only if the caller holds the permission to read it, which `%s` needs.", words(t.singular), r.get.Desc.Name()), 1)
		a.doc += fmt.Sprintf(" Changing it replaces the %s, unless its `%s` is `%s`: then it is changed in place.", words(t.singular), r.stateField, r.inPlace)
	}
	return attrs, nil
}

// generateUserInput writes the spec's Input.
func generateUserInput(g *protogen.GeneratedFile, t resourceType, model, message, client string) {
	r := t.userInput
	ctx := g.QualifiedGoIdent(contextPackage.Ident("Context"))
	coreClient := "*" + g.QualifiedGoIdent(corePackage.Ident("Client"))
	text := camel(string(r.field))
	spec := g.QualifiedGoIdent(frameworkPackage.Ident("BytesInput")) + "[" + model + ", " + message + "]"
	str := g.QualifiedGoIdent(typesPackage.Ident("String"))
	g.P("Input: &", spec, "{")
	g.P("Singular: ", fmt.Sprintf("%q", r.singular), ",")
	g.P("Text: func(m *", model, ") *", str, " { return &m.", text, " },")
	g.P("Base64: func(m *", model, ") *", str, " { return &m.", text, "Base64 },")
	g.P("Set: func(ctx ", ctx, ", client ", coreClient, ", name string, data []byte) (*", g.QualifiedGoIdent(corePackage.Ident("Operation")), "[", message, "], error) {")
	g.P("return ", client, ".", r.set.GoName, "(ctx, &", g.QualifiedGoIdent(r.set.Input.GoIdent), "{Name: name + ", fmt.Sprintf("%q", r.suffix), ", ", fieldNamed(r.set.Input, string(r.field)).GoName, ": data})")
	g.P("},")
	g.P("Get: func(ctx ", ctx, ", client ", coreClient, ", name string) ([]byte, error) {")
	g.P("got, err := ", client, ".", r.get.GoName, "(ctx, &", g.QualifiedGoIdent(r.get.Input.GoIdent), "{Name: name + ", fmt.Sprintf("%q", r.suffix), "})")
	g.P("if err != nil {")
	g.P("return nil, err")
	g.P("}")
	g.P("return got.Get", fieldNamed(r.get.Output, string(r.field)).GoName, "(), nil")
	g.P("},")
	g.P("},")
}

// checkUserInputsFound fails on a user input declared for a resource the
// API doesn't have, or no longer has, in one of the API's packages, those
// of files.
func checkUserInputsFound(files []*protogen.File) error {
	for _, u := range userInputs {
		published := slices.ContainsFunc(files, func(f *protogen.File) bool {
			return strings.HasPrefix(string(u.resource), string(f.Desc.Package())+".")
		})
		if published && !userInputsFound[u.resource] {
			return fmt.Errorf("user input: no resource type %s", u.resource)
		}
	}
	return nil
}
