// protoc-gen-terraform-origincloud generates the provider's resources and
// data sources from the Origin Cloud APIs, over the Go SDK's clients.
//
// A resource message that a service can get by name (AIP-131) becomes a
// resource when the service can also create and delete it (AIP-133,
// AIP-135), and a data source otherwise. The fields' behaviours (AIP-203)
// make the schema: REQUIRED is required, OUTPUT_ONLY computed, and
// IMMUTABLE replaces the resource when it changes. The variables of the
// resource's name before its own, such as project and zone, are required
// and replace it too. Nested messages, repeated fields and maps of
// messages become nested attributes, lists, sets and maps; timestamps and
// durations strings; a oneof's members attributes of which one may be set
// (fields.go). A resource whose state is DELETED or TERMINATED is gone.
//
// A resource type the service also lists (AIP-132) gets a second data
// source, named after its plural, that reads everything the list returns,
// every page of it.
//
// It runs over every file at once (buf's strategy "all"), writing a
// package per API package under internal/services and the list of them in
// internal/provider.
package main

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"cloud.google.com/go/longrunning/autogen/longrunningpb"
	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/pluginpb"
)

const (
	module = "github.com/origincloudhq/terraform-provider-origincloud"

	frameworkPackage  = protogen.GoImportPath(module + "/internal/framework")
	corePackage       = protogen.GoImportPath("go.origincloud.eu/sdk/core")
	contextPackage    = protogen.GoImportPath("context")
	fieldmaskPackage  = protogen.GoImportPath("google.golang.org/protobuf/types/known/fieldmaskpb")
	typesPackage      = protogen.GoImportPath("github.com/hashicorp/terraform-plugin-framework/types")
	resourcePackage   = protogen.GoImportPath("github.com/hashicorp/terraform-plugin-framework/resource")
	datasourcePackage = protogen.GoImportPath("github.com/hashicorp/terraform-plugin-framework/datasource")
	planPackage       = protogen.GoImportPath("github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier")
	validatorPackage  = protogen.GoImportPath("github.com/hashicorp/terraform-plugin-framework/schema/validator")

	resourceSchemaPackage   = protogen.GoImportPath("github.com/hashicorp/terraform-plugin-framework/resource/schema")
	datasourceSchemaPackage = protogen.GoImportPath("github.com/hashicorp/terraform-plugin-framework/datasource/schema")

	operationType = "google.longrunning.Operation"
	emptyType     = "google.protobuf.Empty"
)

// The directories the plugin writes the packages, and the list of them,
// in. The tests generate a test API's elsewhere.
var (
	servicesDir = "internal/services"
	providerDir = "internal/provider"
)

func main() {
	protogen.Options{}.Run(generate)
}

// generate writes the provider's packages for every file to generate.
func generate(gen *protogen.Plugin) error {
	gen.SupportedFeatures = uint64(pluginpb.CodeGeneratorResponse_FEATURE_PROTO3_OPTIONAL)
	var packages []*servicePackage
	methodsCalled = map[protoreflect.FullName]bool{}
	resourcePatterns = map[string]map[string]bool{}
	severalPatterns = map[string]map[string][]string{}
	for _, f := range gen.Files {
		if f.Generate {
			collectPatterns(f)
		}
	}
	for _, f := range gen.Files {
		if !f.Generate {
			continue
		}
		if err := generateFile(gen, f, &packages); err != nil {
			return fmt.Errorf("%s: %w", f.Desc.Path(), err)
		}
	}
	if err := checkTogglesFound(); err != nil {
		return err
	}
	if err := checkAdditionsFound(gen.Files); err != nil {
		return err
	}
	if err := checkAccessesFound(gen.Files); err != nil {
		return err
	}
	if err := checkDeleteOptionsFound(gen.Files); err != nil {
		return err
	}
	if err := checkFreedIDsFound(gen.Files); err != nil {
		return err
	}
	if err := checkRotationsFound(gen.Files); err != nil {
		return err
	}
	if err := checkSecretsFound(gen.Files); err != nil {
		return err
	}
	if err := checkSpellingsFound(gen.Files); err != nil {
		return err
	}
	if err := checkFixedValuesFound(gen.Files); err != nil {
		return err
	}
	if err := checkUpdateWaitsFound(gen.Files); err != nil {
		return err
	}
	if err := checkChosenValuesFound(gen.Files); err != nil {
		return err
	}
	if err := checkMovesFound(gen.Files); err != nil {
		return err
	}
	if err := checkMultiParentsFound(gen.Files); err != nil {
		return err
	}
	if err := checkRevisionsFound(gen.Files); err != nil {
		return err
	}
	if err := checkUserInputsFound(gen.Files); err != nil {
		return err
	}
	if err := checkLaunchesFound(gen.Files); err != nil {
		return err
	}
	if err := checkOutsideFound(gen.Files); err != nil {
		return err
	}
	if err := checkNotExposedFound(gen.Files); err != nil {
		return err
	}
	if err := checkCredentialsFound(gen.Files); err != nil {
		return err
	}
	if err := checkMethodsCalled(gen.Files); err != nil {
		return err
	}
	for _, p := range packages {
		generatePackageList(gen, p)
	}
	generateProviderList(gen, packages)
	return nil
}

// A resource type a service serves, and the methods it has for it.
type resourceType struct {
	file    *protogen.File
	service *protogen.Service
	message *protogen.Message
	// doc follows the resource schema's description, when the provider adds
	// to the message's.
	doc string
	// shortcode is the service's, such as "pvs".
	shortcode string
	// singular is the resource's, such as "storageClass".
	singular string
	// pattern is the one the resource is created in, of patterns.
	pattern  string
	patterns []string
	// The variables of pattern, such as project, zone and volume.
	variables []string
	// places are the parents of a type with several (parents.go), pattern
	// being the first's; movedToParent the attributes of its parents that
	// were fields before.
	places        []place
	movedToParent []string
	relation      string
	// parentPatterns are those of the resource the type is a child of,
	// when that one has several parents.
	parentPatterns []string

	// plural is the resource's, such as "storageClasses".
	plural string

	get, create, update, del, list *protogen.Method

	// revision and launch are set for a resource type that keeps a history
	// of a field, or is launched from a recipe (revisions.go, launches.go).
	revision *resolvedRevision
	launch   *resolvedLaunch
	// userInput is set for a launch with a bytes field of its recipe that
	// no answer returns, which methods of its own read and change
	// (userdata.go).
	userInput *resolvedUserInput
	// addition is set for a resource type that custom methods add and
	// destroy (additions.go): they are its create and delete.
	addition *resolvedAddition
	// access is set for a resource type whose secret value a method of its
	// own reads (accesses.go): its by-name data source calls it.
	access *resolvedAccess
}

// A package of the provider, one per API package: its resources and data
// sources.
type servicePackage struct {
	name                   string
	resources, dataSources []constructor
}

// A constructor is a resource's or data source's: the framework function
// that makes it, such as NewDataSource, and the spec function it takes.
type constructor struct {
	framework, spec string
}

// singleton says that the resource is its parent's only one of its type,
// such as a project's quota (projects/{project}/quota): its pattern ends in
// a literal, not a variable of its own.
func (t resourceType) singleton() bool {
	segments := strings.Split(t.pattern, "/")
	return !patternVariable.MatchString(segments[len(segments)-1])
}

// resourcePatterns are the patterns of the resource types of each service,
// by short code: what tells a resource's parent, which is another resource
// of its service, from the place it is in, such as a project or a zone.
var resourcePatterns map[string]map[string]bool

// collectPatterns records the patterns of the resource types of f's
// services.
func collectPatterns(f *protogen.File) {
	for _, s := range f.Services {
		host, _ := proto.GetExtension(s.Desc.Options(), annotations.E_DefaultHost).(string)
		shortcode, _, _ := strings.Cut(host, ".")
		if shortcode == "" {
			continue
		}
		for _, t := range resourceTypes(f, s, shortcode) {
			collectParents(t)
			if resourcePatterns[shortcode] == nil {
				resourcePatterns[shortcode] = map[string]bool{}
			}
			for _, p := range t.patterns {
				resourcePatterns[shortcode][p] = true
			}
		}
	}
}

// parentResource returns the pattern of the resource the type is a child
// of, when its parent is another resource of its service, such as a
// security group's rule: its last parent variable is then that resource's,
// which the child's attribute of that name refers to by its full name. The
// other variables, such as the project, are the place both are in. A
// singleton, which is its parent's only one, has none: its parent is the
// place.
func (t resourceType) parentResource() (string, bool) {
	segments := strings.Split(t.pattern, "/")
	if t.singleton() || len(segments) < 4 {
		return "", false
	}
	pattern := strings.Join(segments[:len(segments)-2], "/")
	return pattern, resourcePatterns[t.shortcode][pattern]
}

// parentVariables returns the variables of the resource's name before its
// own: all of them for a singleton.
func (t resourceType) parentVariables() []string {
	if t.singleton() {
		return t.variables
	}
	return t.variables[:len(t.variables)-1]
}

// typePrefixes are the services whose resources are named with words of their
// own rather than the service's host label, such as secretmanager's
// origincloud_secret_manager_secret.
var typePrefixes = map[string]string{"secretmanager": "secret_manager"}

// typePrefix is the first part of the Terraform type names of t's service.
func (t resourceType) typePrefix() string {
	if prefix, ok := typePrefixes[t.shortcode]; ok {
		return prefix
	}
	return t.shortcode
}

// managed says that the type is a resource rather than a data source: the
// service creates and deletes it, or it is a singleton the service updates,
// which exists with its parent.
func (t resourceType) managed() bool {
	return t.create != nil || t.managedSingleton()
}

// managedSingleton says that the type is a singleton managed as a
// resource: one the service updates but neither creates nor deletes.
func (t resourceType) managedSingleton() bool {
	return t.singleton() && t.create == nil && t.update != nil && t.del == nil
}

// idField returns the create's field of the id the client chooses
// (AIP-133), such as a CreateProjectRequest's project_id; nil without one.
func (t resourceType) idField() *protogen.Field {
	if t.create == nil || t.singleton() {
		return nil
	}
	return fieldNamed(t.create.Input, snake(t.singular)+"_id")
}

func (p *servicePackage) importPath() protogen.GoImportPath {
	return protogen.GoImportPath(module + "/" + servicesDir + "/" + p.name)
}

// generateFile writes the resources and data sources of one file's
// services into its API package's directory.
func generateFile(gen *protogen.Plugin, f *protogen.File, packages *[]*servicePackage) error {
	pkg := string(f.GoPackageName)
	i := slices.IndexFunc(*packages, func(p *servicePackage) bool { return p.name == pkg })
	if i < 0 {
		*packages = append(*packages, &servicePackage{name: pkg})
		i = len(*packages) - 1
	}
	p := (*packages)[i]
	for _, s := range f.Services {
		host, _ := proto.GetExtension(s.Desc.Options(), annotations.E_DefaultHost).(string)
		if host == "" {
			continue // served by every service, such as operations
		}
		shortcode, _, _ := strings.Cut(host, ".")
		for _, t := range resourceTypes(f, s, shortcode) {
			if err := applyAddition(&t); err != nil {
				return fmt.Errorf("%s: %w", t.message.Desc.Name(), err)
			}
			if err := applyAccess(&t); err != nil {
				return fmt.Errorf("%s: %w", t.message.Desc.Name(), err)
			}
			if err := applyOutside(&t); err != nil {
				return fmt.Errorf("%s: %w", t.message.Desc.Name(), err)
			}
			if err := applyCredential(&t); err != nil {
				return fmt.Errorf("%s: %w", t.message.Desc.Name(), err)
			}
			if err := choosePattern(&t); err != nil {
				return fmt.Errorf("%s: %w", t.message.Desc.Name(), err)
			}
			if err := applyParents(&t); err != nil {
				return fmt.Errorf("%s: %w", t.message.Desc.Name(), err)
			}
			if err := applyRevision(&t); err != nil {
				return fmt.Errorf("%s: %w", t.message.Desc.Name(), err)
			}
			if err := applyLaunch(&t); err != nil {
				return fmt.Errorf("%s: %w", t.message.Desc.Name(), err)
			}
			if err := applyUserInput(&t); err != nil {
				return fmt.Errorf("%s: %w", t.message.Desc.Name(), err)
			}
			g := gen.NewGeneratedFile(path.Join(servicesDir, pkg, snake(t.singular)+".gen.go"), p.importPath())
			g.P("// Code generated by protoc-gen-terraform-origincloud. DO NOT EDIT.")
			g.P("// source: ", f.Desc.Path())
			g.P()
			g.P("package ", pkg)
			var err error
			name := lowerFirst(t.message.GoIdent.GoName)
			switch {
			case !t.managed():
				err = generateDataSource(g, t, name)
				p.dataSources = append(p.dataSources, constructor{"NewDataSource", name + "DataSource"})
			default:
				err = generateResource(g, t)
				p.resources = append(p.resources, constructor{"NewResource", name + "Resource"})
				// Another pattern's, such as a public image, can only be
				// read: by name, through a data source.
				if err == nil && len(t.patterns) > 1 {
					err = generateDataSource(g, t, name+"ByName")
					p.dataSources = append(p.dataSources, constructor{"NewDataSource", name + "ByNameDataSource"})
				}
				// One added is read by its name, in any form the API takes, such
				// as a version's `latest`.
				if err == nil && t.addition != nil {
					err = generateDataSource(g, t, name+"ByName")
					p.dataSources = append(p.dataSources, constructor{"NewDataSource", name + "ByNameDataSource"})
				}
				// One at any of its versions, and the list of them.
				if err == nil && t.revision != nil {
					err = generateDataSource(g, t, name+"ByName")
					p.dataSources = append(p.dataSources, constructor{"NewDataSource", name + "ByNameDataSource"})
					if err == nil {
						err = generateRevisionsDataSource(g, t)
						p.dataSources = append(p.dataSources, constructor{"NewListDataSource", name + "RevisionsDataSource"})
					}
				}
			}
			if err == nil && t.list != nil {
				err = generateListDataSource(g, t)
				p.dataSources = append(p.dataSources, constructor{"NewListDataSource", lowerFirst(t.message.GoIdent.GoName) + "ListDataSource"})
			}
			if err != nil {
				return fmt.Errorf("%s: %w", t.message.Desc.Name(), err)
			}
			callMethods(t)
		}
	}
	return nil
}

// generatePackageList writes the constructors of a package's resources
// and data sources.
func generatePackageList(gen *protogen.Plugin, p *servicePackage) {
	if len(p.resources)+len(p.dataSources) == 0 {
		return
	}
	g := gen.NewGeneratedFile(path.Join(servicesDir, p.name, "services.gen.go"), p.importPath())
	g.P("// Code generated by protoc-gen-terraform-origincloud. DO NOT EDIT.")
	g.P()
	g.P("package ", p.name)
	for _, list := range []struct {
		name, kind   string
		pkg          protogen.GoImportPath
		constructors []constructor
	}{
		{"Resources", "Resource", resourcePackage, p.resources},
		{"DataSources", "DataSource", datasourcePackage, p.dataSources},
	} {
		constructor := "func() " + g.QualifiedGoIdent(list.pkg.Ident(list.kind))
		g.P()
		g.P("// ", list.name, " returns the constructors of the package's ", strings.TrimSpace(words(list.name)), ".")
		g.P("func ", list.name, "() []", constructor, " {")
		g.P("return []", constructor, "{")
		for _, c := range list.constructors {
			g.P(g.QualifiedGoIdent(frameworkPackage.Ident(c.framework)), "(", c.spec, "()),")
		}
		g.P("}")
		g.P("}")
	}
}

// resourceTypes returns the resource types a service gets by name.
func resourceTypes(f *protogen.File, s *protogen.Service, shortcode string) []resourceType {
	methods := map[string]*protogen.Method{}
	for _, m := range s.Methods {
		methods[string(m.Desc.Name())] = m
	}
	var types []resourceType
	for _, m := range s.Methods {
		message := m.Output
		descriptor, _ := proto.GetExtension(message.Desc.Options(), annotations.E_Resource).(*annotations.ResourceDescriptor)
		name := string(message.Desc.Name())
		if descriptor == nil || string(m.Desc.Name()) != "Get"+name || len(descriptor.GetPattern()) == 0 {
			continue
		}
		if isNotExposed(message) {
			continue
		}
		pattern := descriptor.GetPattern()[0]
		types = append(types, resourceType{
			file: f, service: s, message: message,
			shortcode: shortcode,
			singular:  descriptor.GetSingular(),
			plural:    descriptor.GetPlural(),
			pattern:   pattern,
			patterns:  descriptor.GetPattern(),
			variables: patternVariables(pattern),
			get:       m,
			create:    methods["Create"+name],
			update:    methods["Update"+name],
			del:       methods["Delete"+name],
			list:      methods["List"+upperFirst(descriptor.GetPlural())],
		})
	}
	return types
}

var patternVariable = regexp.MustCompile(`\{([a-z_]+)\}`)

var parentBinding = regexp.MustCompile(`\{parent=([^}]+)\}`)

// choosePattern sets the pattern a resource is created in: the one whose
// parent is the one its create's HTTP binding takes, such as a project's
// images rather than the public ones. Without a binding, a resource type
// has to have one pattern.
func choosePattern(t *resourceType) error {
	if t.create == nil {
		return nil
	}
	if t.singleton() {
		return fmt.Errorf("Create%s creates a singleton, the only one of its parent (%s), which isn't supported", t.message.Desc.Name(), t.pattern)
	}
	rule, _ := proto.GetExtension(t.create.Desc.Options(), annotations.E_Http).(*annotations.HttpRule)
	binding := parentBinding.FindStringSubmatch(rule.GetPost())
	if binding == nil {
		if len(t.patterns) > 1 {
			return fmt.Errorf("Create%s has no HTTP binding of its parent to choose one of the patterns %v by", t.message.Desc.Name(), t.patterns)
		}
		return nil
	}
	for _, pattern := range t.patterns {
		segments := strings.Split(pattern, "/")
		if len(segments) < 2 {
			continue
		}
		parent := patternVariable.ReplaceAllString(strings.Join(segments[:len(segments)-2], "/"), "*")
		if parent == binding[1] {
			t.pattern, t.variables = pattern, patternVariables(pattern)
			return nil
		}
	}
	return fmt.Errorf("Create%s's parent %s is that of none of the patterns %v", t.message.Desc.Name(), binding[1], t.patterns)
}

func patternVariables(pattern string) []string {
	var variables []string
	for _, m := range patternVariable.FindAllStringSubmatch(pattern, -1) {
		variables = append(variables, m[1])
	}
	return variables
}

func fieldBehaviors(f *protogen.Field) []annotations.FieldBehavior {
	behaviors, _ := proto.GetExtension(f.Desc.Options(), annotations.E_FieldBehavior).([]annotations.FieldBehavior)
	return behaviors
}

func enumValues(e *protogen.Enum) string {
	var values []string
	for _, v := range e.Values {
		if v.Desc.Number() != 0 {
			values = append(values, "`"+string(v.Desc.Name())+"`")
		}
	}
	return strings.Join(values, ", ")
}

func generateResource(g *protogen.GeneratedFile, t resourceType) error {
	// Terraform could create it but never destroy it: one created outside
	// Terraform is declared so (outside.go), and read only.
	if t.create != nil && t.del == nil {
		return fmt.Errorf("Create%s without Delete%[1]s, and not declared created outside Terraform", t.message.Desc.Name())
	}
	attrs, err := attributes(t, true, lowerFirst(t.message.GoIdent.GoName))
	if err != nil {
		return err
	}
	model := lowerFirst(t.message.GoIdent.GoName) + "Model"
	message := "*" + g.QualifiedGoIdent(t.message.GoIdent)
	client := g.QualifiedGoIdent(t.file.GoImportPath.Ident("New"+strings.TrimSuffix(t.service.GoName, "Service")+"Client")) + "(client)"
	ctx := g.QualifiedGoIdent(contextPackage.Ident("Context"))
	coreClient := "*" + g.QualifiedGoIdent(corePackage.Ident("Client"))
	typeName := "_" + t.typePrefix() + "_" + snake(t.singular)

	generateModel(g, model, "origincloud"+typeName+"'s state", attrs)
	wait, err := waitOf(t)
	if err != nil {
		return err
	}
	if wait != nil {
		t.doc = wait.doc
	}
	generateSchema(g, t, lowerFirst(t.message.GoIdent.GoName), resourceSchemaPackage, attrs)
	generateConversions(g, t, lowerFirst(t.message.GoIdent.GoName), model, message, attrs, true)

	g.P()
	g.P("func ", lowerFirst(t.message.GoIdent.GoName), "Resource() ", g.QualifiedGoIdent(frameworkPackage.Ident("ResourceSpec")), "[", model, ", ", message, "] {")
	g.P("return ", g.QualifiedGoIdent(frameworkPackage.Ident("ResourceSpec")), "[", model, ", ", message, "]{")
	g.P("TypeName: ", fmt.Sprintf("%q", typeName), ",")
	if t.places == nil {
		g.P("Pattern: ", fmt.Sprintf("%q", t.pattern), ",")
	} else {
		g.P("Patterns: []string{", quoted(t.patterns), "},")
	}
	if len(t.movedToParent) > 0 {
		g.P("MovedToParent: []string{", quoted(t.movedToParent), "},")
	}
	g.P("Service: ", fmt.Sprintf("%q", t.shortcode), ",")
	var references []string
	for _, a := range attrs {
		if service := referenceService(a); service != "" && a.kind == "String" && !a.inNested {
			references = append(references, fmt.Sprintf("%q: %q", a.name, service))
		}
	}
	if len(references) > 0 {
		g.P("References: map[string]string{", strings.Join(references, ", "), "},")
	}
	if i := slices.IndexFunc(attrs, func(a attribute) bool { return a.parent != nil }); i >= 0 {
		g.P("Parent: ", fmt.Sprintf("%q", attrs[i].name), ",")
	}
	if oneofs := topLevelOneofs(attrs); len(oneofs) > 0 {
		g.P("Oneofs: [][]string{", strings.Join(oneofs, ", "), "},")
	}
	if id := t.idField(); id != nil {
		g.P("ClientID: func(m *", model, ") ", g.QualifiedGoIdent(typesPackage.Ident("String")), " { return m.", camel(string(id.Desc.Name())), " },")
		g.P("IDAttribute: ", fmt.Sprintf("%q", string(id.Desc.Name())), ",")
		g.P("Singular: ", fmt.Sprintf("%q", words(t.singular)), ",")
		// The top-level attributes that replace it, as their plan
		// modifiers decide.
		g.P("Replaced: func(plan, state, config *", model, ") []string {")
		g.P("var replaced []string")
		for _, a := range attrs {
			// Not a parent's variable: moved to another parent, the
			// resource has another name, which no deleted one had.
			if !a.replace || a.field == nil {
				continue
			}
			changed := "!plan." + a.goName + ".Equal(state." + a.goName + ")"
			if a.message != nil || a.wellKnown != "" {
				changed = "!" + replaceSame(g, a)
			}
			if a.spelling != nil {
				changed = "!" + g.QualifiedGoIdent(frameworkPackage.Ident(a.spelling.framework)) + ".Equal(plan." + a.goName + ".ValueString(), state." + a.goName + ".ValueString())"
			}
			// A oneof's member kept from the state replaces it by the plan,
			// as it switches away from it; any other computed one only
			// when configured.
			if a.computed && !(a.oneof != nil && a.keep) {
				changed = "!config." + a.goName + ".IsNull() && " + changed
			}
			g.P("if ", changed, " {")
			g.P("replaced = append(replaced, ", fmt.Sprintf("%q", a.name), ")")
			g.P("}")
		}
		g.P("return replaced")
		g.P("},")
	}
	g.P("Schema: ", lowerFirst(t.message.GoIdent.GoName), "Schema(),")
	g.P("Name: func(m *", model, ") string { return m.Name.ValueString() },")
	g.P("ToProto: ", lowerFirst(t.message.GoIdent.GoName), "ToProto,")
	g.P("FromProto: ", lowerFirst(t.message.GoIdent.GoName), "FromProto,")

	g.P("UpdateMask: func(plan, state *", model, ") []string {")
	g.P("var mask []string")
	for _, a := range attrs {
		if a.updatable {
			changed := updateChanged(g, a)
			if a.fixed != nil {
				// The API doesn't have the value of a resource that
				// leaves the member that fixes it.
				toProto := lowerFirst(t.message.GoIdent.GoName) + "ToProto"
				changed += " || " + a.fixed.held(g, toProto+"(state)") + " && !" + a.fixed.held(g, toProto+"(plan)")
			}
			g.P("if ", changed, " {")
			g.P("mask = append(mask, ", fmt.Sprintf("%q", a.field.Desc.Name()), ")")
			g.P("}")
		}
	}
	g.P("return mask")
	g.P("},")

	if gone := terminalStates(t.message); len(gone) > 0 {
		var conditions []string
		for _, v := range gone {
			conditions = append(conditions, "p.GetState() == "+g.QualifiedGoIdent(v.GoIdent))
		}
		g.P("Gone: func(p ", message, ") bool { return ", strings.Join(conditions, " || "), " },")
	}

	// The API answers a create repeated with its request id with the
	// resource, except where the answer carries a secret, which only the
	// first one does.
	if slices.ContainsFunc(attrs, func(a attribute) bool { return a.kept }) {
		g.P("RefusesReplays: true,")
	}

	generateMoves(g, t)
	generateRevision(g, t, message, client)
	if t.userInput != nil {
		generateUserInput(g, t, model, message, client)
	}

	// Create
	if t.create == nil {
		if err := generateSingletonCreate(g, t, model, message, client, attrs); err != nil {
			return err
		}
	} else if t.addition != nil {
		if err := generateAdd(g, t, model, message, client); err != nil {
			return err
		}
	} else if err := generateCreate(g, t, model, message, client); err != nil {
		return err
	}

	// Get
	g.P("Get: func(ctx ", ctx, ", client ", coreClient, ", name string) (", message, ", error) {")
	g.P("return ", client, ".", t.get.GoName, "(ctx, &", g.QualifiedGoIdent(t.get.Input.GoIdent), "{Name: name})")
	g.P("},")

	// Update
	if t.update != nil {
		field := fieldOfType(t.update.Input, t.message)
		if field == nil || fieldNamed(t.update.Input, "update_mask") == nil {
			return fmt.Errorf("Update%s's request has no %[1]s or no update_mask", t.message.Desc.Name())
		}
		g.P("Update: func(ctx ", ctx, ", client ", coreClient, ", resource ", message, ", mask []string) (", message, ", error) {")
		call := client + "." + t.update.GoName + "(ctx, &" + g.QualifiedGoIdent(t.update.Input.GoIdent) + "{" +
			field.GoName + ": resource, UpdateMask: &" + g.QualifiedGoIdent(fieldmaskPackage.Ident("FieldMask")) + "{Paths: mask}})"
		switch operationResult(t.update) {
		case t.message.Desc.FullName():
			g.P("op, err := ", call)
			g.P("if err != nil {")
			g.P("return nil, err")
			g.P("}")
			g.P("return op.Wait(ctx)")
		case "":
			if t.update.Output != t.message {
				return fmt.Errorf("Update%s doesn't answer with the %[1]s", t.message.Desc.Name())
			}
			g.P("return ", call)
		default:
			return fmt.Errorf("Update%s's operation doesn't result in the %[1]s", t.message.Desc.Name())
		}
		g.P("},")
	}
	if wait != nil {
		generateWait(g, wait, message)
	}

	// Delete
	hasOption := slices.ContainsFunc(attrs, func(a attribute) bool { return a.deleteOption != nil })
	if hasOption {
		// The delete's options are the state's.
		g.P("DeleteState: func(ctx ", ctx, ", client ", coreClient, ", m *", model, ") error {")
		g.P("name := m.Name.ValueString()")
	} else {
		g.P("Delete: func(ctx ", ctx, ", client ", coreClient, ", name string) error {")
	}
	if t.del == nil {
		// A singleton exists as long as its parent does: destroying it
		// leaves it as it is.
		g.P("return nil")
		g.P("},")
		generateToggles(g, t, model, message, client, attrs)
		generateRotation(g, t, model, message, client, attrs)
		generateRotation(g, t, model, message, client, attrs)
		generateSpelled(g, model, attrs)
		g.P("}")
		g.P("}")
		return nil
	}
	request := g.QualifiedGoIdent(t.del.Input.GoIdent) + "{Name: name"
	for _, a := range attrs {
		if a.deleteOption != nil {
			// The option's field, set from the state.
			request += ", " + a.deleteOption.field.GoName + ": m." + a.goName + ".ValueBool()"
		}
	}
	call := client + "." + t.del.GoName + "(ctx, &" + request + "})"
	if operationResult(t.del) != "" {
		g.P("op, err := ", call)
		g.P("if err != nil {")
		g.P("return err")
		g.P("}")
		g.P("_, err = op.Wait(ctx)")
		g.P("return err")
	} else {
		g.P("_, err := ", call)
		g.P("return err")
	}
	g.P("},")
	var options []*resolvedDeleteOption
	for _, a := range attrs {
		if a.deleteOption != nil {
			options = append(options, a.deleteOption)
		}
		if a.deleteOption != nil && a.deleteOption.frees {
			g.P("FreesIDOnDelete: func(m *", model, ") bool { return m.", a.goName, ".ValueBool() },")
		}
	}
	freed, err := freesIDOnDelete(t, options)
	if err != nil {
		return err
	}
	if freed {
		// Any delete frees it.
		g.P("FreesIDOnDelete: func(*", model, ") bool { return true },")
	}

	generateToggles(g, t, model, message, client, attrs)
	generateRotation(g, t, model, message, client, attrs)
	generateSpelled(g, model, attrs)

	g.P("}")
	g.P("}")
	return nil
}

// generateSpelled writes the spec's spelled attributes, when the resource
// has any.
func generateSpelled(g *protogen.GeneratedFile, model string, attrs []attribute) {
	first := true
	for _, a := range attrs {
		if a.spelling == nil {
			continue
		}
		if first {
			g.P("Spelled: []", g.QualifiedGoIdent(frameworkPackage.Ident("Spelled")), "[", model, "]{")
			first = false
		}
		g.P("{")
		g.P("Attribute: ", fmt.Sprintf("%q", a.name), ",")
		g.P("Spelling: ", g.QualifiedGoIdent(frameworkPackage.Ident(a.spelling.framework)), ",")
		g.P("Value: func(m *", model, ") *", g.QualifiedGoIdent(typesPackage.Ident("String")), " { return &m.", a.goName, " },")
		g.P("},")
	}
	if !first {
		g.P("},")
	}
}

// generateCreate writes the spec's create.
func generateCreate(g *protogen.GeneratedFile, t resourceType, model, message, client string) error {
	c := conv{g}
	ctx := g.QualifiedGoIdent(contextPackage.Ident("Context"))
	coreClient := "*" + g.QualifiedGoIdent(corePackage.Ident("Client"))
	createInput := t.create.Input
	resourceField := fieldOfType(createInput, t.message)
	if resourceField == nil {
		return fmt.Errorf("Create%s's request has no %[1]s field", t.message.Desc.Name())
	}
	// An operation whose result is the resource, or the resource itself.
	switch result := operationResult(t.create); {
	case result == t.message.Desc.FullName():
		g.P("Create: func(ctx ", ctx, ", client ", coreClient, ", plan *", model, ") (*", g.QualifiedGoIdent(corePackage.Ident("Operation")), "[", message, "], error) {")
	case result == "" && t.create.Output == t.message:
		g.P("CreateSync: func(ctx ", ctx, ", client ", coreClient, ", plan *", model, ") (", message, ", error) {")
	default:
		return fmt.Errorf("Create%s answers with neither the %[1]s nor an operation whose result is the %[1]s", t.message.Desc.Name())
	}
	if t.launch != nil {
		// Launched from a template when one is set, with the arguments
		// the configuration sets as its overrides. The user input is part
		// of the recipe, so a launch without a template that sets one is a
		// launch from the recipe alone: CreateInstance has no field for it.
		recipe := t.launch.overrides + "(" + lowerFirst(t.message.GoIdent.GoName) + "ToProto(plan))"
		if t.userInput != nil {
			g.P("recipe := ", recipe)
			g.P("recipe.", t.userInput.recipe.GoName, " = ", c.framework("Bytes"), "(plan.", camel(string(t.userInput.field)), ", plan.", camel(string(t.userInput.field)), "Base64)")
			recipe = "recipe"
		}
		template := "plan." + camel(string(t.launch.template))
		g.P("if ", template, ".ValueString() != \"\" {")
		g.P("return ", client, ".", t.launch.method.GoName, "(ctx, &", g.QualifiedGoIdent(t.launch.method.Input.GoIdent), "{")
		g.P("Parent: ", parentExpression(g, t, "plan"), ",")
		g.P(fieldNamed(t.launch.method.Input, string(t.launch.template)).GoName, ": ", template, ".ValueString(),")
		g.P(fieldNamed(t.launch.method.Input, string(t.launch.data)).GoName, ": ", recipe, ",")
		g.P("})")
		g.P("}")
		if t.userInput != nil {
			g.P("if len(recipe.", t.userInput.recipe.GoName, ") > 0 {")
			g.P("return ", client, ".", t.launch.method.GoName, "(ctx, &", g.QualifiedGoIdent(t.launch.method.Input.GoIdent), "{")
			g.P("Parent: ", parentExpression(g, t, "plan"), ",")
			g.P(fieldNamed(t.launch.method.Input, string(t.launch.data)).GoName, ": recipe,")
			g.P("})")
			g.P("}")
		}
	}
	g.P("return ", client, ".", t.create.GoName, "(ctx, &", g.QualifiedGoIdent(createInput.GoIdent), "{")
	if id := t.idField(); id != nil {
		g.P(id.GoName, ": plan.", camel(string(id.Desc.Name())), ".ValueString(),")
	}
	if len(t.variables) > 1 {
		if fieldNamed(createInput, "parent") == nil {
			return fmt.Errorf("Create%s's request has no parent", t.message.Desc.Name())
		}
		g.P("Parent: ", parentExpression(g, t, "plan"), ",")
	}
	g.P(resourceField.GoName, ": ", lowerFirst(t.message.GoIdent.GoName), "ToProto(plan),")
	g.P("})")
	g.P("},")

	return nil
}

// generateSingletonCreate writes a singleton's create, which updates it,
// as it exists with its parent: the fields the configuration sets are
// sent, and those it leaves out keep the API's values.
func generateSingletonCreate(g *protogen.GeneratedFile, t resourceType, model, message, client string, attrs []attribute) error {
	ctx := g.QualifiedGoIdent(contextPackage.Ident("Context"))
	coreClient := "*" + g.QualifiedGoIdent(corePackage.Ident("Client"))
	field := fieldOfType(t.update.Input, t.message)
	if field == nil || fieldNamed(t.update.Input, "update_mask") == nil {
		return fmt.Errorf("Update%s's request has no %[1]s or no update_mask", t.message.Desc.Name())
	}
	g.P("CreateSync: func(ctx ", ctx, ", client ", coreClient, ", plan *", model, ") (", message, ", error) {")
	g.P("resource := ", lowerFirst(t.message.GoIdent.GoName), "ToProto(plan)")
	g.P("resource.Name = ", nameExpression(t.pattern, "plan"))
	g.P("var mask []string")
	for _, a := range attrs {
		if a.updatable {
			g.P("if ", g.QualifiedGoIdent(frameworkPackage.Ident("IsSet")), "(plan.", a.goName, ") {")
			g.P("mask = append(mask, ", fmt.Sprintf("%q", a.field.Desc.Name()), ")")
			g.P("}")
		}
	}
	// Nothing configured: nothing to send, as the API refuses an empty
	// mask.
	g.P("if len(mask) == 0 {")
	g.P("return ", client, ".", t.get.GoName, "(ctx, &", g.QualifiedGoIdent(t.get.Input.GoIdent), "{Name: resource.Name})")
	g.P("}")
	if err := generateSingletonUpdate(g, t, client, "resource", "mask", "nil, "); err != nil {
		return err
	}
	g.P("},")

	// Terraform owns the fields it set; destroyed, it unsets them.
	// Required fields aren't owned: the configuration always sets them, and
	// destroying the singleton can't unset them.
	g.P("Configured: func(config *", model, ") []string {")
	g.P("var fields []string")
	for _, a := range attrs {
		if a.updatable && !a.required {
			g.P("if !config.", a.goName, ".IsNull() {")
			g.P("fields = append(fields, ", fmt.Sprintf("%q", a.field.Desc.Name()), ")")
			g.P("}")
		}
	}
	g.P("return fields")
	g.P("},")
	// Unknown, as the API answers with no value or, for a field that falls
	// back to a default when unset, the default.
	g.P("Release: func(plan, config *", model, ", owned []string) {")
	for _, a := range attrs {
		if a.updatable && a.computed {
			g.P("if config.", a.goName, ".IsNull() && ", g.QualifiedGoIdent(protogen.GoImportPath("slices").Ident("Contains")), "(owned, ", fmt.Sprintf("%q", a.field.Desc.Name()), ") {")
			g.P("plan.", a.goName, " = ", conv{g}.unknown(a))
			g.P("}")
		}
	}
	g.P("},")
	g.P("Clear: func(ctx ", ctx, ", client ", coreClient, ", name string, fields []string) error {")
	g.P("resource := &", g.QualifiedGoIdent(t.message.GoIdent), "{Name: name}")
	if err := generateSingletonUpdate(g, t, client, "resource", "fields", ""); err != nil {
		return err
	}
	g.P("},")
	return nil
}

// generateSingletonUpdate writes the statements updating a singleton,
// resource, with the fields of mask, and returning; prefix comes before
// the error in what is returned, "nil, " when the resource is returned
// too, and only the error is returned when prefix is empty.
func generateSingletonUpdate(g *protogen.GeneratedFile, t resourceType, client, resource, mask, prefix string) error {
	field := fieldOfType(t.update.Input, t.message)
	call := client + "." + t.update.GoName + "(ctx, &" + g.QualifiedGoIdent(t.update.Input.GoIdent) + "{" +
		field.GoName + ": " + resource + ", UpdateMask: &" + g.QualifiedGoIdent(fieldmaskPackage.Ident("FieldMask")) + "{Paths: " + mask + "}})"
	switch operationResult(t.update) {
	case t.message.Desc.FullName():
		g.P("op, err := ", call)
		g.P("if err != nil {")
		g.P("return ", prefix, "err")
		g.P("}")
		if prefix == "" {
			g.P("_, err = op.Wait(ctx)")
			g.P("return err")
		} else {
			g.P("return op.Wait(ctx)")
		}
	case "":
		if prefix == "" {
			g.P("_, err := ", call)
			g.P("return err")
		} else {
			g.P("return ", call)
		}
	default:
		return fmt.Errorf("Update%s's operation doesn't result in the %[1]s", t.message.Desc.Name())
	}
	return nil
}

// generateToggles writes the spec's toggles, when the resource has any.
func generateToggles(g *protogen.GeneratedFile, t resourceType, model, message, client string, attrs []attribute) {
	toggleType := g.QualifiedGoIdent(frameworkPackage.Ident("Toggle")) + "[" + model + ", " + message + "]"
	ctx := g.QualifiedGoIdent(contextPackage.Ident("Context"))
	coreClient := "*" + g.QualifiedGoIdent(corePackage.Ident("Client"))
	operation := "*" + g.QualifiedGoIdent(corePackage.Ident("Operation")) + "[" + message + "]"
	first := true
	for _, a := range attrs {
		if a.toggle == nil {
			continue
		}
		if first {
			g.P("Toggles: []", toggleType, "{")
			first = false
		}
		state := "p.Get" + a.toggle.state.GoName + "()"
		g.P("{")
		g.P("Planned: func(m *", model, ") ", g.QualifiedGoIdent(typesPackage.Ident("Bool")), " { return m.", a.goName, " },")
		g.P("IsSet: func(p ", message, ") bool { return ", state, " == ", g.QualifiedGoIdent(a.toggle.on.GoIdent), " },")
		g.P("IsClear: func(p ", message, ") bool { return ", state, " == ", g.QualifiedGoIdent(a.toggle.off.GoIdent), " },")
		for _, m := range []struct {
			field  string
			method *protogen.Method
		}{{"Set", a.toggle.set}, {"Clear", a.toggle.clear}} {
			// A method that answers with the resource itself, not an operation.
			if operationResult(m.method) == "" {
				g.P(m.field, "Sync: func(ctx ", ctx, ", client ", coreClient, ", name string) (", message, ", error) {")
			} else {
				g.P(m.field, ": func(ctx ", ctx, ", client ", coreClient, ", name string) (", operation, ", error) {")
			}
			g.P("return ", client, ".", m.method.GoName, "(ctx, &", g.QualifiedGoIdent(m.method.Input.GoIdent), "{Name: name})")
			g.P("},")
		}
		if a.toggle.clearBeforeDelete {
			g.P("ClearBeforeDelete: true,")
		}
		g.P("},")
	}
	if !first {
		g.P("},")
	}
}

func generateDataSource(g *protogen.GeneratedFile, t resourceType, name string) error {
	attrs, err := attributes(t, false, name)
	if err != nil {
		return err
	}
	// The value a method of its own reads is the by-name data source's.
	byName := t.access != nil && strings.HasSuffix(name, "ByName")
	if byName {
		attrs = append(attrs, accessAttribute(t))
	}
	model := name + "Model"
	message := "*" + g.QualifiedGoIdent(t.message.GoIdent)
	client := g.QualifiedGoIdent(t.file.GoImportPath.Ident("New"+strings.TrimSuffix(t.service.GoName, "Service")+"Client")) + "(client)"
	typeName := "_" + t.typePrefix() + "_" + snake(t.singular)
	spec := g.QualifiedGoIdent(frameworkPackage.Ident("DataSourceSpec"))

	generateModel(g, model, "origincloud"+typeName+"'s state", attrs)
	generateSchema(g, t, name, datasourceSchemaPackage, attrs)
	generateConversions(g, t, name, model, message, attrs, false)

	g.P()
	g.P("func ", name, "DataSource() ", spec, "[", model, ", ", message, "] {")
	g.P("return ", spec, "[", model, ", ", message, "]{")
	g.P("TypeName: ", fmt.Sprintf("%q", typeName), ",")
	g.P("Schema: ", name, "Schema(),")
	g.P("Name: func(m *", model, ") string { return m.Name.ValueString() },")
	g.P("FromProto: ", name, "FromProto,")
	g.P("Get: func(ctx ", g.QualifiedGoIdent(contextPackage.Ident("Context")), ", client *", g.QualifiedGoIdent(corePackage.Ident("Client")), ", name string) (", message, ", error) {")
	if byName {
		g.P("name = ", g.QualifiedGoIdent(frameworkPackage.Ident("DefaultLatest")), "(name, ", fmt.Sprintf("%q", "/"+collectionOf(t)+"/"), ")")
	}
	g.P("return ", client, ".", t.get.GoName, "(ctx, &", g.QualifiedGoIdent(t.get.Input.GoIdent), "{Name: name})")
	g.P("},")
	if byName {
		generateAccess(g, t, model, client)
	}
	g.P("}")
	g.P("}")
	return nil
}

// collectionOf is the collection segment of t's name, such as "versions".
func collectionOf(t resourceType) string {
	segments := strings.Split(t.pattern, "/")
	return segments[len(segments)-2]
}

// generateListDataSource writes the data source that reads everything a
// resource type's List method returns. Its items are the data source's
// attributes, all computed: a data source type's items reuse its model and
// conversion, a resource type's get their own, without the resource's
// name variables and toggles.
func generateListDataSource(g *protogen.GeneratedFile, t resourceType) error {
	name := lowerFirst(t.message.GoIdent.GoName)
	method := t.list.Desc.Name()
	items := fieldOfType(t.list.Output, t.message)
	if items == nil || !items.Desc.IsList() {
		return fmt.Errorf("%s's response has no repeated %s field", method, t.message.Desc.Name())
	}
	paginated := fieldNamed(t.list.Input, "page_token") != nil && fieldNamed(t.list.Output, "next_page_token") != nil
	// Other fields, such as a filter, are left unset, which lists
	// everything; a required one, such as the organization projects are
	// listed in, is a required attribute.
	var filters []attribute
	for _, f := range t.list.Input.Fields {
		switch f.Desc.Name() {
		case "parent", "page_size", "page_token":
		default:
			if !slices.Contains(fieldBehaviors(f), annotations.FieldBehavior_REQUIRED) {
				continue
			}
			a := attribute{name: string(f.Desc.Name()), goName: f.GoName, field: f, required: true, doc: prose(f.Comments.Leading)}
			kind, err := scalar(&a, f)
			if err != nil || f.Desc.IsList() || f.Desc.HasPresence() {
				return fmt.Errorf("%s's request field %s is required, and only a required string, number, boolean or enum is supported", method, f.Desc.Name())
			}
			a.kind = kind
			if a.enum != nil {
				a.doc = strings.TrimSpace(a.doc + " One of " + enumValues(a.enum) + ".")
			}
			filters = append(filters, a)
		}
	}
	if hasParent := fieldNamed(t.list.Input, "parent") != nil; hasParent != (len(t.variables) > 1) {
		return fmt.Errorf("%s's request has a parent only when the resource's name has one", method)
	}

	// A resource's items have conversions of their own.
	prefix := name
	if t.create != nil {
		prefix = name + "Item"
	}
	itemAttrs, err := attributes(t, false, prefix)
	if err != nil {
		return err
	}
	for i := range itemAttrs {
		itemAttrs[i].required, itemAttrs[i].computed = false, true
	}
	itemModel, itemFromProto := name+"Model", name+"FromProto"
	message := "*" + g.QualifiedGoIdent(t.message.GoIdent)
	typeName := "_" + t.typePrefix() + "_" + snake(t.plural)
	if t.create != nil {
		// A resource: its state isn't an item's.
		itemModel, itemFromProto = name+"ItemModel", name+"ItemFromProto"
		generateModel(g, itemModel, "an item of origincloud"+typeName, itemAttrs)
		generateConversions(g, t, name+"Item", itemModel, message, itemAttrs, false)
	}

	listAttr := snake(t.plural)
	if t.plural == "" || listAttr == snake(t.singular) {
		return fmt.Errorf("the resource's plural %q isn't distinct from its singular", t.plural)
	}
	// A parent the list may leave out, such as the roles', which then lists
	// the predefined ones, is an optional argument.
	parent := fieldNamed(t.list.Input, "parent")
	optionalParent := parent != nil && slices.Contains(fieldBehaviors(parent), annotations.FieldBehavior_OPTIONAL)
	if optionalParent && len(t.parentVariables()) != 1 {
		return fmt.Errorf("%s's parent is optional, which is supported only for a parent of one variable", method)
	}
	var attrs []attribute
	parentVariables := t.parentVariables()
	if t.places != nil {
		attrs, parentVariables = listParentAttributes(t), nil
	}
	if t.childOfSeveralParents() {
		// The places are set above; the parent is the last variable's.
		parentVariables = t.parentVariables()
	}
	for i, v := range parentVariables {
		if t.childOfSeveralParents() && i < len(parentVariables)-1 {
			continue
		}
		a := attribute{
			name: v, goName: camel(v), kind: "String", required: !optionalParent, optional: optionalParent,
			doc: fmt.Sprintf("The %s whose %s to list.", words(v), words(t.plural)),
		}
		if i == len(parentVariables)-1 {
			if pattern, ok := t.parentResource(); ok {
				a.parent = t.parentReference(pattern, words(v))
				a.doc = fmt.Sprintf("The %s whose %s to list. %s", words(v), words(t.plural), a.parent.sentence())
			}
		}
		if optionalParent {
			a.doc += " Left out, the request names no parent."
		}
		attrs = append(attrs, a)
	}
	for _, f := range filters {
		if slices.ContainsFunc(attrs, func(b attribute) bool { return b.name == f.name }) || f.name == snake(t.plural) {
			return fmt.Errorf("%s's request field %s is already an attribute", method, f.name)
		}
	}
	attrs = append(attrs, filters...)
	listDoc := prose(items.Comments.Leading)
	if paginated {
		listDoc = fmt.Sprintf("The %s listed, from every page.", words(t.plural))
	}
	model := name + "ListModel"
	spec := g.QualifiedGoIdent(frameworkPackage.Ident("ListDataSourceSpec"))
	schemaPackage := datasourceSchemaPackage
	client := g.QualifiedGoIdent(t.file.GoImportPath.Ident("New"+strings.TrimSuffix(t.service.GoName, "Service")+"Client")) + "(client)"

	g.P()
	g.P("// ", model, " is origincloud", typeName, "'s state.")
	g.P("type ", model, " struct {")
	for _, a := range attrs {
		g.P(a.goName, " ", g.QualifiedGoIdent(typesPackage.Ident(a.kind)), " `tfsdk:\"", a.name, "\"`")
	}
	g.P(items.GoName, " []", itemModel, " `tfsdk:\"", listAttr, "\"`")
	g.P("}")

	g.P()
	g.P("func ", name, "ListSchema() ", g.QualifiedGoIdent(schemaPackage.Ident("Schema")), " {")
	g.P("return ", g.QualifiedGoIdent(schemaPackage.Ident("Schema")), "{")
	g.P("MarkdownDescription: ", fmt.Sprintf("%q", prose(t.list.Comments.Leading)), ",")
	g.P("Attributes: map[string]", g.QualifiedGoIdent(schemaPackage.Ident("Attribute")), "{")
	for _, a := range attrs {
		g.P(fmt.Sprintf("%q", a.name), ": ", g.QualifiedGoIdent(schemaPackage.Ident(a.kind+"Attribute")), "{")
		g.P("MarkdownDescription: ", fmt.Sprintf("%q", a.doc), ",")
		if a.optional {
			g.P("Optional: true,")
		} else {
			g.P("Required: true,")
		}
		if validators := attributeValidators(conv{g}, a, attrs); len(validators) > 0 {
			g.P("Validators: []", g.QualifiedGoIdent(validatorPackage.Ident(a.kind)), "{", strings.Join(validators, ", "), "},")
		}
		g.P("},")
	}
	g.P(fmt.Sprintf("%q", listAttr), ": ", g.QualifiedGoIdent(schemaPackage.Ident("ListNestedAttribute")), "{")
	g.P("MarkdownDescription: ", fmt.Sprintf("%q", listDoc), ",")
	g.P("Computed: true,")
	g.P("NestedObject: ", g.QualifiedGoIdent(schemaPackage.Ident("NestedAttributeObject")), "{")
	generateAttributes(g, schemaPackage, itemAttrs)
	g.P("},")
	g.P("},")
	g.P("},")
	g.P("}")
	g.P("}")

	var fields []string
	if len(t.variables) > 1 {
		expression := parentExpression(g, t, "m")
		if optionalParent {
			expression = conv{g}.framework("UnlessNull") + "(m." + attrs[0].goName + ", " + expression + ")"
		}
		fields = append(fields, "Parent: "+expression)
	}
	for _, p := range t.places {
		f := t.listFilter(p.variable)
		if f == nil {
			continue
		}
		service, err := filterService(f)
		if err != nil {
			return err
		}
		c := conv{g}
		fields = append(fields, fmt.Sprintf("%s: %s(m.%s, %q, %q, m.%s)", f.GoName, c.framework("PlaceFilter"), camel(t.places[0].variable), service, p.collection, camel(p.variable)))
	}
	for _, f := range filters {
		fields = append(fields, f.goName+": "+conv{g}.toProto(f, "m."+f.goName))
	}
	request := "&" + g.QualifiedGoIdent(t.list.Input.GoIdent) + "{" + strings.Join(fields, ", ") + "}"
	g.P()
	g.P("func ", name, "ListDataSource() ", spec, "[", model, "] {")
	g.P("return ", spec, "[", model, "]{")
	g.P("TypeName: ", fmt.Sprintf("%q", typeName), ",")
	g.P("Schema: ", name, "ListSchema(),")
	g.P("List: func(ctx ", g.QualifiedGoIdent(contextPackage.Ident("Context")), ", client *", g.QualifiedGoIdent(corePackage.Ident("Client")), ", m *", model, ") error {")
	// Empty rather than null when the list is.
	g.P("m.", items.GoName, " = []", itemModel, "{}")
	if paginated {
		g.P("for p, err := range ", client, ".All", items.GoName, "(ctx, ", request, ") {")
		g.P("if err != nil {")
		g.P("return err")
		g.P("}")
	} else {
		g.P("page, err := ", client, ".", t.list.GoName, "(ctx, ", request, ")")
		g.P("if err != nil {")
		g.P("return err")
		g.P("}")
		g.P("for _, p := range page.Get", items.GoName, "() {")
	}
	// Gone, though listed for a while, such as a terminated instance.
	if states := terminalStates(t.message); len(states) > 0 {
		var conditions []string
		for _, v := range states {
			conditions = append(conditions, "p.GetState() == "+g.QualifiedGoIdent(v.GoIdent))
		}
		g.P("if ", strings.Join(conditions, " || "), " {")
		g.P("continue")
		g.P("}")
	}
	g.P("var item ", itemModel)
	g.P("if err := ", itemFromProto, "(p, &item); err != nil {")
	g.P("return err")
	g.P("}")
	g.P("m.", items.GoName, " = append(m.", items.GoName, ", item)")
	g.P("}")
	g.P("return nil")
	g.P("},")
	g.P("}")
	g.P("}")
	return nil
}

func generateModel(g *protogen.GeneratedFile, model, doc string, attrs []attribute) {
	g.P()
	g.P("// ", model, " is ", doc, ".")
	g.P("type ", model, " struct {")
	for _, a := range attrs {
		g.P(a.goName, " ", g.QualifiedGoIdent(typesPackage.Ident(a.kind)), " `tfsdk:\"", a.name, "\"`")
	}
	g.P("}")
}

func generateSchema(g *protogen.GeneratedFile, t resourceType, name string, schemaPackage protogen.GoImportPath, attrs []attribute) {
	doc := prose(t.message.Comments.Leading)
	if t.managedSingleton() && schemaPackage == resourceSchemaPackage {
		singular, parent := words(t.singular), "parent"
		if vars := t.parentVariables(); len(vars) > 0 {
			parent = words(vars[len(vars)-1])
		}
		doc = strings.TrimSpace(doc + "\n\n" + fmt.Sprintf("Every %s has its %s, which exists with it: creating this resource updates the existing %[2]s with the settings configured, and the rest keep their values. Destroying it unsets the settings Terraform set, leaving the others as they are; to stop managing it without unsetting them, remove it from the state instead (a `removed` block with `lifecycle { destroy = false }`, or `terraform state rm`). Manage each %[2]s with one resource only: two would undo each other's settings.", parent, singular))
	}
	if t.doc != "" && schemaPackage == resourceSchemaPackage {
		doc = strings.TrimSpace(doc + "\n\n" + t.doc)
	}
	g.P()
	g.P("func ", name, "Schema() ", g.QualifiedGoIdent(schemaPackage.Ident("Schema")), " {")
	g.P("return ", g.QualifiedGoIdent(schemaPackage.Ident("Schema")), "{")
	g.P("MarkdownDescription: ", fmt.Sprintf("%q", doc), ",")
	generateAttributes(g, schemaPackage, attrs)
	g.P("}")
	g.P("}")
}

// generateProviderList writes the constructors of every package's
// resources and data sources, for the provider to serve.
func generateProviderList(gen *protogen.Plugin, packages []*servicePackage) {
	g := gen.NewGeneratedFile(path.Join(providerDir, "services.gen.go"), protogen.GoImportPath(module+"/"+providerDir))
	g.P("// Code generated by protoc-gen-terraform-origincloud. DO NOT EDIT.")
	g.P()
	g.P("package ", path.Base(providerDir))
	for _, list := range []struct {
		name, kind string
		pkg        protogen.GoImportPath
	}{
		{"Resources", "Resource", resourcePackage},
		{"DataSources", "DataSource", datasourcePackage},
	} {
		constructor := "func() " + g.QualifiedGoIdent(list.pkg.Ident(list.kind))
		g.P()
		g.P("// service", list.name, " returns the constructors of every package's ", strings.TrimSpace(words(list.name)), ".")
		g.P("func service", list.name, "() []", constructor, " {")
		g.P("var all []", constructor)
		for _, p := range packages {
			if len(p.resources)+len(p.dataSources) > 0 {
				g.P("all = append(all, ", g.QualifiedGoIdent(p.importPath().Ident(list.name)), "()...)")
			}
		}
		g.P("return all")
		g.P("}")
	}
}

// The values of a resource's state enum that mean it is gone, though the
// API still returns it for a while: soft-deleted (AIP-164), or terminated,
// as an instance is.
var terminalStateNames = []protoreflect.Name{"DELETED", "TERMINATED"}

// terminalStates returns the values of a resource's state enum that mean
// it is gone.
func terminalStates(m *protogen.Message) []*protogen.EnumValue {
	state := fieldNamed(m, "state")
	if state == nil || state.Enum == nil {
		return nil
	}
	var gone []*protogen.EnumValue
	for _, v := range state.Enum.Values {
		if slices.Contains(terminalStateNames, v.Desc.Name()) {
			gone = append(gone, v)
		}
	}
	return gone
}

// operationResult returns the result type of a method answering with an
// operation; empty for any other method.
func operationResult(m *protogen.Method) protoreflect.FullName {
	info, _ := proto.GetExtension(m.Desc.Options(), longrunningpb.E_OperationInfo).(*longrunningpb.OperationInfo)
	if m.Output.Desc.FullName() != operationType || info == nil {
		return ""
	}
	name := protoreflect.FullName(info.GetResponseType())
	if !strings.Contains(string(name), ".") {
		name = m.Desc.ParentFile().Package().Append(name.Name())
	}
	return name
}

// nameExpression returns the Go expression building a singleton's name
// from a model's variables: "projects/" + plan.Project.ValueString() +
// "/quota".
func nameExpression(pattern, model string) string {
	return segmentsExpression(strings.Split(pattern, "/"), model)
}

// parentExpression returns the Go expression building a resource's parent
// from a model's variables: "projects/" + plan.Project.ValueString() + ...
func parentExpression(g *protogen.GeneratedFile, t resourceType, model string) string {
	if t.places != nil && !t.childOfSeveralParents() {
		return placeExpression(conv{g}, t, model)
	}
	if _, ok := t.parentResource(); ok {
		// The parent's full name holds its whole place.
		variables := t.parentVariables()
		return conv{g}.framework("ParentPath") + "(" + model + "." + camel(variables[len(variables)-1]) + ")"
	}
	segments := strings.Split(t.pattern, "/")
	return segmentsExpression(segments[:len(segments)-2], model)
}

func segmentsExpression(segments []string, model string) string {
	var parts []string
	literal := ""
	for i, s := range segments {
		if i > 0 {
			literal += "/"
		}
		v := patternVariable.FindStringSubmatch(s)
		if v == nil {
			literal += s
			continue
		}
		if literal != "" {
			parts = append(parts, fmt.Sprintf("%q", literal))
			literal = ""
		}
		parts = append(parts, model+"."+camel(v[1])+".ValueString()")
	}
	if literal != "" {
		parts = append(parts, fmt.Sprintf("%q", literal))
	}
	return strings.Join(parts, " + ")
}

func fieldOfType(m *protogen.Message, t *protogen.Message) *protogen.Field {
	for _, f := range m.Fields {
		if f.Message == t {
			return f
		}
	}
	return nil
}

func fieldNamed(m *protogen.Message, name string) *protogen.Field {
	for _, f := range m.Fields {
		if string(f.Desc.Name()) == name {
			return f
		}
	}
	return nil
}

// A proto comment without the API linter's directives, `(-- ... --)`.
var linterDirective = regexp.MustCompile(`(?s)\(--.*?--\)`)

// terraformTerms rewrite what the API's comments tell a client to call
// into what a configuration reads instead. A comment worded otherwise is
// left as the API has it.
var terraformTerms = []struct{ api, terraform string }{
	{"with the location service (`location.origincloudapis.eu`)", "with the `origincloud_location_zones` data source"},
}

// prose returns a comment as Markdown: its lines joined, its paragraphs
// kept, and the terms of terraformTerms rewritten.
func prose(c protogen.Comments) string {
	text := strings.TrimSpace(linterDirective.ReplaceAllString(string(c), ""))
	var paragraphs []string
	for _, p := range strings.Split(text, "\n\n") {
		var lines []string
		for _, line := range strings.Split(p, "\n") {
			if line = strings.TrimSpace(line); line != "" {
				lines = append(lines, line)
			}
		}
		if len(lines) > 0 {
			paragraphs = append(paragraphs, strings.Join(lines, " "))
		}
	}
	text = strings.Join(paragraphs, "\n\n")
	for _, r := range terraformTerms {
		text = strings.ReplaceAll(text, r.api, r.terraform)
	}
	return text
}

// snake returns a lowerCamel name in snake case: storageClass is
// storage_class.
func snake(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsUpper(r) {
			b.WriteByte('_')
			r = unicode.ToLower(r)
		}
		b.WriteRune(r)
	}
	return b.String()
}

// words returns a name as words: storage_class or storageClass is
// "storage class".
func words(s string) string { return strings.ReplaceAll(snake(s), "_", " ") }

// camel returns a snake_case name in Go's CamelCase: storage_class is
// StorageClass.
func camel(s string) string {
	var b strings.Builder
	for _, part := range strings.Split(s, "_") {
		if part != "" {
			b.WriteString(strings.ToUpper(part[:1]) + part[1:])
		}
	}
	return b.String()
}

func lowerFirst(s string) string { return strings.ToLower(s[:1]) + s[1:] }

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// topLevelOneofs returns the members of each oneof among attrs' top-level
// attributes, in the order of their fields, as Go literals of their
// names, for the upgrade of a state written before the fields were a
// oneof.
func topLevelOneofs(attrs []attribute) []string {
	var order []*protogen.Oneof
	members := map[*protogen.Oneof][]string{}
	for _, a := range attrs {
		if a.oneof == nil || a.inNested {
			continue
		}
		if _, ok := members[a.oneof]; !ok {
			order = append(order, a.oneof)
		}
		members[a.oneof] = append(members[a.oneof], a.name)
	}
	var oneofs []string
	for _, o := range order {
		oneofs = append(oneofs, "{"+quoted(members[o])+"}")
	}
	return oneofs
}
