package main

import (
	"go/format"
	"strconv"
	"strings"
	"testing"

	_ "cloud.google.com/go/longrunning/autogen/longrunningpb"
	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/encoding/prototext"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	_ "google.golang.org/protobuf/types/known/emptypb"
	_ "google.golang.org/protobuf/types/known/fieldmaskpb"
	_ "google.golang.org/protobuf/types/known/structpb"
	_ "google.golang.org/protobuf/types/known/timestamppb"
	"google.golang.org/protobuf/types/pluginpb"
)

// widgets is an API of the shape the generator reads: a resource, Widget,
// that can be created, updated, deleted and listed, and a data source,
// Gadget. Both have output-only repeated string fields.
const widgets = `
name: "test/widgets/v1/widget.proto"
package: "test.widgets.v1"
dependency: [
  "google/api/client.proto", "google/api/field_behavior.proto", "google/api/resource.proto",
  "google/longrunning/operations.proto", "google/protobuf/empty.proto", "google/protobuf/field_mask.proto"
]
syntax: "proto3"
options { go_package: "example.com/sdk/widgets/v1;widgetsv1" }
service {
  name: "WidgetService"
  options { [google.api.default_host]: "widgets.origincloudapis.eu" }
  method { name: "GetWidget" input_type: ".test.widgets.v1.GetWidgetRequest" output_type: ".test.widgets.v1.Widget" }
  method { name: "ListWidgets" input_type: ".test.widgets.v1.ListWidgetsRequest" output_type: ".test.widgets.v1.ListWidgetsResponse" }
  method {
    name: "CreateWidget" input_type: ".test.widgets.v1.CreateWidgetRequest" output_type: ".google.longrunning.Operation"
    options { [google.longrunning.operation_info] { response_type: "Widget" metadata_type: "Widget" } }
  }
  method { name: "UpdateWidget" input_type: ".test.widgets.v1.UpdateWidgetRequest" output_type: ".test.widgets.v1.Widget" }
  method { name: "DeleteWidget" input_type: ".test.widgets.v1.NameRequest" output_type: ".google.protobuf.Empty" }
  method { name: "GetGadget" input_type: ".test.widgets.v1.NameRequest" output_type: ".test.widgets.v1.Gadget" }
}
message_type {
  name: "Widget"
  options { [google.api.resource] { type: "widgets.origincloudapis.eu/Widget" pattern: "projects/{project}/widgets/{widget}" singular: "widget" plural: "widgets" } }
  field { name: "name" number: 1 label: LABEL_OPTIONAL type: TYPE_STRING options { [google.api.field_behavior]: IDENTIFIER } }
  field { name: "aliases" number: 3 label: LABEL_REPEATED type: TYPE_STRING options { [google.api.field_behavior]: OUTPUT_ONLY } }
}
message_type {
  name: "Gadget"
  options { [google.api.resource] { type: "widgets.origincloudapis.eu/Gadget" pattern: "gadgets/{gadget}" singular: "gadget" plural: "gadgets" } }
  field { name: "name" number: 1 label: LABEL_OPTIONAL type: TYPE_STRING options { [google.api.field_behavior]: IDENTIFIER } }
  field { name: "parts" number: 2 label: LABEL_REPEATED type: TYPE_STRING options { [google.api.field_behavior]: OUTPUT_ONLY } }
}
message_type {
  name: "NameRequest"
  field { name: "name" number: 1 label: LABEL_OPTIONAL type: TYPE_STRING }
}
message_type {
  name: "GetWidgetRequest"
  field { name: "name" number: 1 label: LABEL_OPTIONAL type: TYPE_STRING }
}
message_type {
  name: "ListWidgetsRequest"
  field { name: "parent" number: 1 label: LABEL_OPTIONAL type: TYPE_STRING }
  field { name: "page_size" number: 2 label: LABEL_OPTIONAL type: TYPE_INT32 }
  field { name: "page_token" number: 3 label: LABEL_OPTIONAL type: TYPE_STRING }
}
message_type {
  name: "ListWidgetsResponse"
  field { name: "widgets" number: 1 label: LABEL_REPEATED type: TYPE_MESSAGE type_name: ".test.widgets.v1.Widget" }
  field { name: "next_page_token" number: 2 label: LABEL_OPTIONAL type: TYPE_STRING }
}
message_type {
  name: "CreateWidgetRequest"
  field { name: "parent" number: 1 label: LABEL_OPTIONAL type: TYPE_STRING }
  field { name: "widget" number: 2 label: LABEL_OPTIONAL type: TYPE_MESSAGE type_name: ".test.widgets.v1.Widget" }
}
message_type {
  name: "UpdateWidgetRequest"
  field { name: "widget" number: 1 label: LABEL_OPTIONAL type: TYPE_MESSAGE type_name: ".test.widgets.v1.Widget" }
  field { name: "update_mask" number: 2 label: LABEL_OPTIONAL type: TYPE_MESSAGE type_name: ".google.protobuf.FieldMask" }
}
`

// run generates the provider from widgets, changed by change, and returns
// the generated files by name, or the generator's error.
func run(t *testing.T, change func(*descriptorpb.FileDescriptorProto)) (map[string]string, string) {
	t.Helper()
	saved := toggles
	toggles = nil // the toggles are PVS's
	t.Cleanup(func() { toggles = saved })

	file := new(descriptorpb.FileDescriptorProto)
	if err := prototext.Unmarshal([]byte(widgets), file); err != nil {
		t.Fatal(err)
	}
	if change != nil {
		change(file)
	}
	gen, err := protogen.Options{}.New(request(t, file))
	if err != nil {
		t.Fatal(err)
	}
	if err := generate(gen); err != nil {
		return nil, err.Error()
	}
	resp := gen.Response()
	if resp.Error != nil {
		return nil, resp.GetError()
	}
	files := map[string]string{}
	for _, f := range resp.GetFile() {
		if _, err := format.Source([]byte(f.GetContent())); err != nil {
			t.Errorf("%s isn't Go: %v", f.GetName(), err)
		}
		files[f.GetName()] = f.GetContent()
	}
	return files, ""
}

// request returns the plugin's request to generate file.
func request(t *testing.T, file *descriptorpb.FileDescriptorProto) *pluginpb.CodeGeneratorRequest {
	t.Helper()
	req := &pluginpb.CodeGeneratorRequest{FileToGenerate: []string{file.GetName()}}
	seen := map[string]bool{}
	for _, dep := range file.GetDependency() {
		d, err := protoregistry.GlobalFiles.FindFileByPath(dep)
		if err != nil {
			t.Fatal(err)
		}
		req.ProtoFile = appendWithImports(req.ProtoFile, d, seen)
	}
	req.ProtoFile = append(req.ProtoFile, file)
	return req
}

// appendWithImports appends d to files after its imports, each once.
func appendWithImports(files []*descriptorpb.FileDescriptorProto, d protoreflect.FileDescriptor, seen map[string]bool) []*descriptorpb.FileDescriptorProto {
	if seen[d.Path()] {
		return files
	}
	seen[d.Path()] = true
	for i := 0; i < d.Imports().Len(); i++ {
		files = appendWithImports(files, d.Imports().Get(i).FileDescriptor, seen)
	}
	return append(files, protodesc.ToFileDescriptorProto(d))
}

func message(file *descriptorpb.FileDescriptorProto, name string) *descriptorpb.DescriptorProto {
	for _, m := range file.GetMessageType() {
		if m.GetName() == name {
			return m
		}
	}
	panic("no message " + name)
}

func contains(t *testing.T, name, code string, want ...string) {
	t.Helper()
	// Formatted, so that the alignment of fields doesn't matter.
	formatted, err := format.Source([]byte(code))
	if err != nil {
		t.Fatalf("%s isn't Go: %v", name, err)
	}
	collapsed := strings.Join(strings.Fields(string(formatted)), " ")
	for _, w := range want {
		if !strings.Contains(collapsed, w) {
			t.Errorf("%s has no %q:\n%s", name, w, formatted)
		}
	}
}

func TestRepeatedStringsAreListsOfStrings(t *testing.T) {
	files, failure := run(t, nil)
	if failure != "" {
		t.Fatal(failure)
	}
	// Output only, in a resource: computed, never sent, empty rather than
	// null.
	widget := files["internal/services/widgetsv1/widget.gen.go"]
	contains(t, "widget.gen.go", widget,
		"Aliases types.List `tfsdk:\"aliases\"`",
		`"aliases": schema.ListAttribute{ MarkdownDescription: "", Computed: true, ElementType: types.StringType, },`,
		"m.Aliases = framework.StringList(p.GetAliases())",
	)
	if strings.Contains(widget, "Aliases: ") {
		t.Error("an output-only list is sent")
	}

	gadget := files["internal/services/widgetsv1/gadget.gen.go"]
	contains(t, "gadget.gen.go", gadget,
		`"parts": schema.ListAttribute{ MarkdownDescription: "", Computed: true, ElementType: types.StringType, },`,
		"m.Parts = framework.StringList(p.GetParts())",
	)
}

func TestAListedResourceTypeGetsAListDataSource(t *testing.T) {
	files, failure := run(t, nil)
	if failure != "" {
		t.Fatal(failure)
	}
	widget := files["internal/services/widgetsv1/widget.gen.go"]
	contains(t, "widget.gen.go", widget,
		// A resource's items have a model of their own, without its name variables.
		"type widgetItemModel struct { ID types.String `tfsdk:\"id\"` Name types.String `tfsdk:\"name\"` Aliases types.List `tfsdk:\"aliases\"` }",
		"type widgetListModel struct { Project types.String `tfsdk:\"project\"` Widgets []widgetItemModel `tfsdk:\"widgets\"` }",
		`TypeName: "_widgets_widgets",`,
		// Paginated: every page.
		`range v1.NewWidgetClient(client).AllWidgets(ctx, &v1.ListWidgetsRequest{Parent: "projects/" + m.Project.ValueString()})`,
		"m.Widgets = []widgetItemModel{}",
	)
	services := files["internal/services/widgetsv1/services.gen.go"]
	contains(t, "services.gen.go", services,
		"framework.NewResource(widgetResource()),",
		"framework.NewListDataSource(widgetListDataSource()),",
		"framework.NewDataSource(gadgetDataSource()),",
	)
	if strings.Contains(services, "gadgetListDataSource") {
		t.Error("a resource type the service doesn't list has a list data source")
	}
}

// A list request's optional fields, such as a filter, are left unset.
func TestAListRequestsOptionalFieldsAreLeftUnset(t *testing.T) {
	files, failure := run(t, func(file *descriptorpb.FileDescriptorProto) {
		m := message(file, "ListWidgetsRequest")
		m.Field = append(m.Field, &descriptorpb.FieldDescriptorProto{
			Name: proto.String("filter"), Number: proto.Int32(4),
			Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
			Options: behaviors(annotations.FieldBehavior_OPTIONAL),
		})
	})
	if failure != "" {
		t.Fatal(failure)
	}
	contains(t, "widget.gen.go", files["internal/services/widgetsv1/widget.gen.go"],
		`AllWidgets(ctx, &v1.ListWidgetsRequest{Parent: "projects/" + m.Project.ValueString()})`)
}

func TestTheAPIsTermsBecomeTerraformsInDescriptions(t *testing.T) {
	got := prose(protogen.Comments("For every zone's volumes, list the zones whose `services` name `pvs`\n with the location service\n (`location.origincloudapis.eu`), then each zone's volumes.\n"))
	want := "For every zone's volumes, list the zones whose `services` name `pvs` with the `origincloud_location_zones` data source, then each zone's volumes."
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func behaviors(b ...annotations.FieldBehavior) *descriptorpb.FieldOptions {
	options := new(descriptorpb.FieldOptions)
	proto.SetExtension(options, annotations.E_FieldBehavior, b)
	return options
}

// withField adds a field, in prototext, to the message named to, and the
// messages after it, also in prototext, to the file.
func withField(to, field string, messages ...string) func(*descriptorpb.FileDescriptorProto) {
	return func(file *descriptorpb.FileDescriptorProto) {
		f := new(descriptorpb.FieldDescriptorProto)
		if err := prototext.Unmarshal([]byte(field), f); err != nil {
			panic(err)
		}
		m := message(file, to)
		m.Field = append(m.Field, f)
		for _, text := range messages {
			d := new(descriptorpb.DescriptorProto)
			if err := prototext.Unmarshal([]byte(text), d); err != nil {
				panic(err)
			}
			if d.GetOptions().GetMapEntry() {
				m.NestedType = append(m.NestedType, d)
			} else {
				file.MessageType = append(file.MessageType, d)
			}
		}
	}
}

// In an immutable field's elements, any change replaces the resource, so
// an immutable field there needs no identity.
func TestAnImmutableFieldsElementsMayBeImmutable(t *testing.T) {
	files, failure := run(t, withField("Widget", `name: "routes" number: 9 label: LABEL_REPEATED type: TYPE_MESSAGE type_name: ".test.widgets.v1.Route" options { [google.api.field_behavior]: IMMUTABLE }`,
		`name: "Route" field { name: "dest" number: 1 label: LABEL_OPTIONAL type: TYPE_STRING options { [google.api.field_behavior]: IMMUTABLE } }`))
	if failure != "" {
		t.Fatal(failure)
	}
	contains(t, "widget.gen.go", files["internal/services/widgetsv1/widget.gen.go"],
		`"dest": schema.StringAttribute{ MarkdownDescription: "", Optional: true, Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseNonNullStateForUnknown()}, },`,
		"listplanmodifier.UseStateForUnknown(), framework.ListReplaceIfSent(",
	)
}

// An INPUT_ONLY field is never read back: the state keeps what the plan
// set, and it isn't computed, as nothing answers with it.
func TestAnInputOnlyFieldIsKeptFromThePlan(t *testing.T) {
	files, failure := run(t, withField("Widget", `name: "passphrase" number: 9 label: LABEL_OPTIONAL type: TYPE_STRING options { [google.api.field_behavior]: [INPUT_ONLY, REQUIRED] }`))
	if failure != "" {
		t.Fatal(failure)
	}
	code := files["internal/services/widgetsv1/widget.gen.go"]
	contains(t, "widget.gen.go", code,
		`"passphrase": schema.StringAttribute{ MarkdownDescription: "The API never returns it: the state keeps the configured value, and an imported widget has none.", Required: true,`,
	)
	// Only the data source, whose attributes are all computed, reads it.
	if n := strings.Count(code, "p.GetPassphrase()"); n != 1 {
		t.Errorf("the input-only field is read %d times, not by the data source alone:\n%s", n, code)
	}
}

// An enum's unset value can't be configured, so an optional enum left out
// is the API's to choose: optional and computed, null while it has chosen
// none.
func TestAnOptionalEnumIsChosenByTheAPI(t *testing.T) {
	files, failure := run(t, func(file *descriptorpb.FileDescriptorProto) {
		e := new(descriptorpb.EnumDescriptorProto)
		if err := prototext.Unmarshal([]byte(`name: "Phase" value { name: "PHASE_UNSPECIFIED" number: 0 } value { name: "ACTIVE" number: 1 }`), e); err != nil {
			t.Fatal(err)
		}
		file.EnumType = append(file.EnumType, e)
		withField("Widget", `name: "phase" number: 9 label: LABEL_OPTIONAL type: TYPE_ENUM type_name: ".test.widgets.v1.Phase" options { [google.api.field_behavior]: OPTIONAL }`)(file)
	})
	if failure != "" {
		t.Fatal(failure)
	}
	contains(t, "widget.gen.go", files["internal/services/widgetsv1/widget.gen.go"],
		"Optional: true, Computed: true, Validators: []validator.String{framework.OneOf(\"ACTIVE\")}, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},",
		"m.Phase = framework.ChosenEnum(p.GetPhase())",
	)
}

// withParts gives Widget a child, Part, with the methods to create, read,
// list and delete it.
func withParts(file *descriptorpb.FileDescriptorProto) {
	for _, text := range []string{
		`name: "GetPart" input_type: ".test.widgets.v1.GetWidgetRequest" output_type: ".test.widgets.v1.Part"`,
		`name: "ListParts" input_type: ".test.widgets.v1.ListWidgetsRequest" output_type: ".test.widgets.v1.ListPartsResponse"`,
		`name: "CreatePart" input_type: ".test.widgets.v1.CreatePartRequest" output_type: ".test.widgets.v1.Part"`,
		`name: "DeletePart" input_type: ".test.widgets.v1.NameRequest" output_type: ".google.protobuf.Empty"`,
	} {
		m := new(descriptorpb.MethodDescriptorProto)
		if err := prototext.Unmarshal([]byte(text), m); err != nil {
			panic(err)
		}
		file.Service[0].Method = append(file.Service[0].Method, m)
	}
	for _, text := range []string{
		`name: "Part"
		 options { [google.api.resource] { type: "widgets.origincloudapis.eu/Part" pattern: "projects/{project}/widgets/{widget}/parts/{part}" singular: "part" plural: "parts" } }
		 field { name: "name" number: 1 label: LABEL_OPTIONAL type: TYPE_STRING options { [google.api.field_behavior]: IDENTIFIER } }
		 field { name: "size" number: 2 label: LABEL_OPTIONAL type: TYPE_INT64 options { [google.api.field_behavior]: REQUIRED [google.api.field_behavior]: IMMUTABLE } }`,
		`name: "ListPartsResponse"
		 field { name: "parts" number: 1 label: LABEL_REPEATED type: TYPE_MESSAGE type_name: ".test.widgets.v1.Part" }
		 field { name: "next_page_token" number: 2 label: LABEL_OPTIONAL type: TYPE_STRING }`,
		`name: "CreatePartRequest"
		 field { name: "parent" number: 1 label: LABEL_OPTIONAL type: TYPE_STRING }
		 field { name: "part" number: 2 label: LABEL_OPTIONAL type: TYPE_MESSAGE type_name: ".test.widgets.v1.Part" }`,
	} {
		d := new(descriptorpb.DescriptorProto)
		if err := prototext.Unmarshal([]byte(text), d); err != nil {
			panic(err)
		}
		file.MessageType = append(file.MessageType, d)
	}
}

// A resource whose parent is another resource of its service, as a rule is
// a security group's, takes the parent's full name: it validates it, sends
// the parent's relative name, and keeps the full name in its state. A
// resource whose parent is only a place, a project, doesn't.
func TestAChildTakesItsParentsFullName(t *testing.T) {
	files, failure := run(t, withParts)
	if failure != "" {
		t.Fatal(failure)
	}
	part := files["internal/services/widgetsv1/part.gen.go"]
	contains(t, "part.gen.go", part,
		`Validators: []validator.String{framework.ParentReference("widgets", "projects/{project}/widgets/{widget}", "widget")},`,
		"m.Widget = framework.ParentOf(\"widgets\", p.GetName())",
		`Parent: "widget",`,
		"Parent: framework.ParentPath(plan.Widget),",
		// The listing takes it too.
		"Parent: framework.ParentPath(m.Widget)",
		"`//widgets.origincloudapis.eu/projects/{project}/widgets/{widget}`. `project` must be the one it is in. Changing it replaces the part.",
	)
	// The project is a place: a bare id, as before.
	widget := files["internal/services/widgetsv1/widget.gen.go"]
	contains(t, "widget.gen.go", widget, `Parent: "projects/" + plan.Project.ValueString(),`, "m.Project = types.StringValue(values[0])")
	if strings.Contains(widget, "ParentReference") || strings.Contains(widget, "Parent: \"project\"") {
		t.Errorf("a project is taken for a parent resource:\n%s", widget)
	}
}

// twoPatterns gives Widget a second pattern, before its own, and binds
// CreateWidget's parent to parent when it isn't empty.
func twoPatterns(parent string) func(*descriptorpb.FileDescriptorProto) {
	return func(file *descriptorpb.FileDescriptorProto) {
		r := proto.GetExtension(message(file, "Widget").GetOptions(), annotations.E_Resource).(*annotations.ResourceDescriptor)
		r.Pattern = append([]string{"widgets/{widget}"}, r.Pattern...)
		if parent == "" {
			return
		}
		for _, m := range file.GetService()[0].GetMethod() {
			if m.GetName() == "CreateWidget" {
				proto.SetExtension(m.Options, annotations.E_Http, &annotations.HttpRule{Pattern: &annotations.HttpRule_Post{Post: "/v1/{parent=" + parent + "}/widgets"}, Body: "widget"})
			}
		}
	}
}

// A resource type with two patterns, as images have, a project's and the
// public ones, is created in the one its create's parent takes, and read by
// name in any through a data source.
func TestAResourceWithTwoPatterns(t *testing.T) {
	files, failure := run(t, twoPatterns("projects/*"))
	if failure != "" {
		t.Fatal(failure)
	}
	widget := files["internal/services/widgetsv1/widget.gen.go"]
	contains(t, "widget.gen.go", widget,
		`Parent: "projects/" + plan.Project.ValueString(),`,
		`framework.NameValues("projects/{project}/widgets/{widget}", p.GetName())`,
		"func widgetByNameDataSource() framework.DataSourceSpec[widgetByNameModel, *v1.Widget]",
	)
	contains(t, "services.gen.go", files["internal/services/widgetsv1/services.gen.go"], "framework.NewDataSource(widgetByNameDataSource()),")
	for _, tc := range []struct{ parent, want string }{
		{"", "Widget: CreateWidget has no HTTP binding of its parent to choose one of the patterns"},
		{"organizations/*", "Widget: CreateWidget's parent organizations/* is that of none of the patterns"},
	} {
		if _, failure := run(t, twoPatterns(tc.parent)); !strings.Contains(failure, tc.want) {
			t.Errorf("generation failed with %q, want %q", failure, tc.want)
		}
	}
}

// A resource type declared to have several parents takes an attribute for
// each, one of which is set, and is listed under either, the first parent's
// list limited to another where the list request has a field of its name.
func TestAResourceWithSeveralParents(t *testing.T) {
	saved := multiParents
	t.Cleanup(func() { multiParents = saved })
	multiParents = []multiParent{{resource: "test.widgets.v1.Widget", movedToParent: []string{"project"}}}

	files, failure := run(t, severalParents("organizations", "projects"))
	if failure != "" {
		t.Fatal(failure)
	}
	widget := files["internal/services/widgetsv1/widget.gen.go"]
	contains(t, "widget.gen.go", widget,
		`Patterns: []string{"organizations/{organization}/widgets/{widget}", "projects/{project}/widgets/{widget}"},`,
		`MovedToParent: []string{"project"},`,
		`Validators: []validator.String{framework.BareID(), framework.ExactlyOne("organization", "project")},`,
		`framework.PlaceValues(p.GetName(), "organizations/{organization}/widgets/{widget}", "projects/{project}/widgets/{widget}")`,
		"m.Organization = places[0] m.Project = places[1]",
		`Parent: framework.PlaceName(framework.Place{Collection: "organizations", ID: plan.Organization}, framework.Place{Collection: "projects", ID: plan.Project}),`,
		// The list request of the widgets has no project filter.
		`framework.ExactlyOne("organization", "project")`,
	)

	files, failure = run(t, func(file *descriptorpb.FileDescriptorProto) {
		severalParents("organizations", "projects")(file)
		filter := &descriptorpb.FieldOptions{}
		proto.SetExtension(filter, annotations.E_ResourceReference, &annotations.ResourceReference{Type: "resourcemanager.origincloudapis.eu/Project"})
		m := message(file, "ListWidgetsRequest")
		m.Field = append(m.Field, &descriptorpb.FieldDescriptorProto{
			Name: proto.String("project"), Number: proto.Int32(9), Type: descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(), Options: filter,
		})
	})
	if failure != "" {
		t.Fatal(failure)
	}
	contains(t, "widget.gen.go", files["internal/services/widgetsv1/widget.gen.go"],
		`framework.AtLeastOne("organization", "project")`,
		`Project: framework.PlaceFilter(m.Organization, "resourcemanager", "projects", m.Project)`,
	)

	for _, tc := range []struct {
		parents []string
		want    string
	}{
		{[]string{"organizations"}, "Widget: several parents: Create"},
		{nil, "Widget: CreateWidget has no HTTP binding of its parent"},
	} {
		change := severalParents("organizations", "projects")
		_, failure := run(t, func(file *descriptorpb.FileDescriptorProto) {
			change(file)
			bind(file, tc.parents...)
		})
		if !strings.Contains(failure, tc.want) {
			t.Errorf("bound to %v, generation failed with %q, want %q", tc.parents, failure, tc.want)
		}
	}
	multiParents = []multiParent{{resource: "test.widgets.v1.Sprocket"}}
	if _, failure := run(t, nil); !strings.Contains(failure, "several parents: no resource type test.widgets.v1.Sprocket") {
		t.Errorf("a declaration of a type the API hasn't failed with %q", failure)
	}
}

// severalParents gives the widgets a pattern under each collection's
// parent, and their create a binding of each.
func severalParents(collections ...string) func(*descriptorpb.FileDescriptorProto) {
	return func(file *descriptorpb.FileDescriptorProto) {
		r := proto.GetExtension(message(file, "Widget").GetOptions(), annotations.E_Resource).(*annotations.ResourceDescriptor)
		r.Pattern = nil
		for _, c := range collections {
			r.Pattern = append(r.Pattern, c+"/{"+strings.TrimSuffix(c, "s")+"}/widgets/{widget}")
		}
		bind(file, collections...)
	}
}

// bind gives CreateWidget an HTTP binding of each collection's parent.
func bind(file *descriptorpb.FileDescriptorProto, collections ...string) {
	rule := &annotations.HttpRule{}
	for i, c := range collections {
		binding := &annotations.HttpRule{Pattern: &annotations.HttpRule_Post{Post: "/v1/{parent=" + c + "/*}/widgets"}, Body: "widget"}
		if i == 0 {
			rule = binding
		} else {
			rule.AdditionalBindings = append(rule.AdditionalBindings, binding)
		}
	}
	for _, m := range file.GetService()[0].GetMethod() {
		if m.GetName() == "CreateWidget" {
			if m.Options == nil {
				m.Options = &descriptorpb.MethodOptions{}
			}
			proto.SetExtension(m.Options, annotations.E_Http, rule)
		}
	}
}

// A child of a resource with several parents has its parent's places, and
// takes a parent of any of its patterns.
func TestAChildOfAResourceWithSeveralParents(t *testing.T) {
	saved := multiParents
	t.Cleanup(func() { multiParents = saved })
	multiParents = []multiParent{{resource: "test.widgets.v1.Widget", relation: "in"}}

	parts := func(collections ...string) func(*descriptorpb.FileDescriptorProto) {
		return func(file *descriptorpb.FileDescriptorProto) {
			withParts(file)
			severalParents("organizations", "projects")(file)
			r := proto.GetExtension(message(file, "Part").GetOptions(), annotations.E_Resource).(*annotations.ResourceDescriptor)
			r.Pattern = nil
			for _, c := range collections {
				r.Pattern = append(r.Pattern, c+"/{"+strings.TrimSuffix(c, "s")+"}/widgets/{widget}/parts/{part}")
			}
			for _, m := range file.GetService()[0].GetMethod() {
				if m.GetName() == "CreatePart" {
					m.Options = &descriptorpb.MethodOptions{}
					proto.SetExtension(m.Options, annotations.E_Http, &annotations.HttpRule{Pattern: &annotations.HttpRule_Post{Post: "/v1/{parent=projects/*/widgets/*}/parts"}, Body: "part"})
				}
			}
		}
	}

	files, failure := run(t, parts("projects", "organizations"))
	if failure != "" {
		t.Fatal(failure)
	}
	const organization, project = "organizations/{organization}/widgets/{widget}", "projects/{project}/widgets/{widget}"
	contains(t, "part.gen.go", files["internal/services/widgetsv1/part.gen.go"],
		`framework.ParentReference("widgets", "`+organization+`", "widget", "`+project+`")`,
		`Patterns: []string{"`+organization+`/parts/{part}", "`+project+`/parts/{part}"},`,
		`Validators: []validator.String{framework.BareID(), framework.ExactlyOne("organization", "project")},`,
		"m.Organization = places[0] m.Project = places[1] m.Widget = framework.ParentOf(\"widgets\", p.GetName())",
		"Parent: framework.ParentPath(plan.Widget),",
		"Parent: framework.ParentPath(m.Widget)",
	)

	if _, failure := run(t, parts("projects")); !strings.Contains(failure, "have none under the parent's "+organization) {
		t.Errorf("a child without a pattern under each of its parent's: %q", failure)
	}
}

// A list request's required field, such as the organization projects are
// listed in, is a required attribute of the list data source, sent in the
// request.
func TestAListRequestsRequiredFieldIsARequiredAttribute(t *testing.T) {
	files, failure := run(t, func(file *descriptorpb.FileDescriptorProto) {
		m := message(file, "ListWidgetsRequest")
		m.Field = append(m.Field, &descriptorpb.FieldDescriptorProto{
			Name: proto.String("owner"), Number: proto.Int32(4), JsonName: proto.String("owner"),
			Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
			Options: behaviors(annotations.FieldBehavior_REQUIRED),
		})
	})
	if failure != "" {
		t.Fatal(failure)
	}
	contains(t, "widget.gen.go", files["internal/services/widgetsv1/widget.gen.go"],
		"type widgetListModel struct { Project types.String `tfsdk:\"project\"` Owner types.String `tfsdk:\"owner\"`",
		`"owner": schema1.StringAttribute{ MarkdownDescription: "", Required: true, },`,
		`&v1.ListWidgetsRequest{Parent: "projects/" + m.Project.ValueString(), Owner: m.Owner.ValueString()}`,
	)
}

// The id the client chooses (AIP-133) is a required attribute replacing
// the resource, sent in the create and read from the name.
func TestAClientChosenIdIsAnAttribute(t *testing.T) {
	files, failure := run(t, withField("CreateWidgetRequest", `name: "widget_id" number: 9 label: LABEL_OPTIONAL type: TYPE_STRING options { [google.api.field_behavior]: REQUIRED }`))
	if failure != "" {
		t.Fatal(failure)
	}
	contains(t, "widget.gen.go", files["internal/services/widgetsv1/widget.gen.go"],
		`"widget_id": schema.StringAttribute{ MarkdownDescription: "The widget's id, the last segment of its name. Changing it replaces the widget.", Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}, },`,
		"WidgetId: plan.WidgetId.ValueString(),",
		"m.WidgetId = types.StringValue(values[1])",
	)
}

// withSingleton adds a singleton, projects/{project}/settings, with the
// field given in prototext, and the methods given in prototext.
func withSingleton(field string, methods ...string) func(*descriptorpb.FileDescriptorProto) {
	return func(file *descriptorpb.FileDescriptorProto) {
		withField("NameRequest", `name: "dummy" number: 2 label: LABEL_OPTIONAL type: TYPE_STRING`,
			`name: "Settings"
			 options { [google.api.resource] { type: "widgets.origincloudapis.eu/Settings" pattern: "projects/{project}/settings" singular: "settings" plural: "allSettings" } }
			 field { name: "name" number: 1 label: LABEL_OPTIONAL type: TYPE_STRING options { [google.api.field_behavior]: IDENTIFIER } }
			 `+field,
			`name: "UpdateSettingsRequest"
			 field { name: "settings" number: 1 label: LABEL_OPTIONAL type: TYPE_MESSAGE type_name: ".test.widgets.v1.Settings" }
			 field { name: "update_mask" number: 2 label: LABEL_OPTIONAL type: TYPE_MESSAGE type_name: ".google.protobuf.FieldMask" }`)(file)
		withMethods(methods...)(file)
	}
}

// withMethods adds the methods, given in prototext, to the service.
func withMethods(methods ...string) func(*descriptorpb.FileDescriptorProto) {
	return func(file *descriptorpb.FileDescriptorProto) {
		for _, text := range methods {
			m := new(descriptorpb.MethodDescriptorProto)
			if err := prototext.Unmarshal([]byte(text), m); err != nil {
				panic(err)
			}
			file.Service[0].Method = append(file.Service[0].Method, m)
		}
	}
}

const (
	getSettings    = `name: "GetSettings" input_type: ".test.widgets.v1.NameRequest" output_type: ".test.widgets.v1.Settings"`
	updateSettings = `name: "UpdateSettings" input_type: ".test.widgets.v1.UpdateSettingsRequest" output_type: ".google.longrunning.Operation"
		options { [google.longrunning.operation_info] { response_type: "Settings" metadata_type: "Settings" } }`
	budget = `field { name: "budget" number: 2 label: LABEL_OPTIONAL type: TYPE_INT64 oneof_index: 0 proto3_optional: true options { [google.api.field_behavior]: OPTIONAL } }
		oneof_decl { name: "_budget" }`
)

// A singleton the service updates is a resource, whose create and destroy
// update it; an update answering with an operation is waited on.
func TestASingletonIsAResource(t *testing.T) {
	files, failure := run(t, withSingleton(budget, getSettings, updateSettings))
	if failure != "" {
		t.Fatal(failure)
	}
	settings := files["internal/services/widgetsv1/settings.gen.go"]
	contains(t, "settings.gen.go", settings,
		`resource.Name = "projects/" + plan.Project.ValueString() + "/settings"`,
		`if len(mask) == 0 { return v1.NewWidgetClient(client).GetSettings(ctx, &v1.NameRequest{Name: resource.Name}) }`,
		"return op.Wait(ctx)",
		`Clear: func(ctx context.Context, client *core.Client, name string, fields []string) error { resource := &v1.Settings{Name: name}`,
		"_, err = op.Wait(ctx) return err",
		`if config.Budget.IsNull() && slices.Contains(owned, "budget") { plan.Budget = types.Int64Unknown() }`,
		"Destroying it unsets the settings Terraform set",
	)
	contains(t, "services.gen.go", files["internal/services/widgetsv1/services.gen.go"], "framework.NewResource(settingsResource()),")
}

// A singleton's repeated and map fields can't have presence, but are
// chosen as a field with presence is: optional and computed, kept while
// left out, and released, to be sent empty, once owned and removed.
func TestASingletonsRepeatedFieldsAreChosen(t *testing.T) {
	files, failure := run(t, withSingleton(budget+`
		field { name: "contacts" number: 3 label: LABEL_REPEATED type: TYPE_STRING options { [google.api.field_behavior]: OPTIONAL } }
		field { name: "tags" number: 4 label: LABEL_REPEATED type: TYPE_MESSAGE type_name: ".test.widgets.v1.Settings.TagsEntry" options { [google.api.field_behavior]: OPTIONAL } }
		nested_type {
		  name: "TagsEntry" options { map_entry: true }
		  field { name: "key" number: 1 label: LABEL_OPTIONAL type: TYPE_STRING }
		  field { name: "value" number: 2 label: LABEL_OPTIONAL type: TYPE_STRING }
		}`, getSettings, updateSettings))
	if failure != "" {
		t.Fatal(failure)
	}
	contains(t, "settings.gen.go", files["internal/services/widgetsv1/settings.gen.go"],
		`"contacts": schema.ListAttribute{ MarkdownDescription: "Left out, Terraform doesn't manage it, and it keeps its current value; set to `+"`[]`"+`, or removed from the configuration once set, it is emptied.", Optional: true, Computed: true, ElementType: types.StringType, Validators: []validator.List{framework.ElementCheck{}}, PlanModifiers: []planmodifier.List{listplanmodifier.UseStateForUnknown()}, },`,
		`"tags": schema.MapAttribute{ MarkdownDescription: "Left out, Terraform doesn't manage it, and it keeps its current value; set to `+"`{}`"+`, or removed from the configuration once set, it is emptied.", Optional: true, Computed: true,`,
		`PlanModifiers: []planmodifier.Map{mapplanmodifier.UseStateForUnknown()},`,
		`if framework.IsSet(plan.Contacts) { mask = append(mask, "contacts") }`,
		`if !config.Tags.IsNull() { fields = append(fields, "tags") }`,
		`if config.Contacts.IsNull() && slices.Contains(owned, "contacts") { plan.Contacts = types.ListUnknown(types.StringType) }`,
		`if config.Tags.IsNull() && slices.Contains(owned, "tags") { plan.Tags = types.MapUnknown(types.StringType) }`,
	)
}

// A singleton the service only reads is a data source.
func TestAReadOnlySingletonIsADataSource(t *testing.T) {
	files, failure := run(t, withSingleton(`field { name: "limit" number: 2 label: LABEL_OPTIONAL type: TYPE_INT64 options { [google.api.field_behavior]: OUTPUT_ONLY } }`, getSettings))
	if failure != "" {
		t.Fatal(failure)
	}
	contains(t, "services.gen.go", files["internal/services/widgetsv1/services.gen.go"], "framework.NewDataSource(settingsDataSource()),")
	if strings.Contains(files["internal/services/widgetsv1/services.gen.go"], "settingsResource") {
		t.Error("a read-only singleton is a resource")
	}
}

func TestSingletonsThatFailGeneration(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*descriptorpb.FileDescriptorProto)
		want   string
	}{
		{
			name:   "an optional field without presence",
			change: withSingleton(`field { name: "budget" number: 2 label: LABEL_OPTIONAL type: TYPE_INT64 options { [google.api.field_behavior]: OPTIONAL } }`, getSettings, updateSettings),
			want:   "Settings: field budget: a singleton's OPTIONAL field needs explicit presence (proto3 optional)",
		},
		{
			name: "a create",
			change: withSingleton(budget, getSettings, updateSettings,
				`name: "CreateSettings" input_type: ".test.widgets.v1.UpdateSettingsRequest" output_type: ".test.widgets.v1.Settings"`,
				`name: "DeleteSettings" input_type: ".test.widgets.v1.NameRequest" output_type: ".google.protobuf.Empty"`),
			want: "Settings: CreateSettings creates a singleton, the only one of its parent (projects/{project}/settings), which isn't supported",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, failure := run(t, tc.change); !strings.Contains(failure, tc.want) {
				t.Errorf("generation failed with %q, want %q", failure, tc.want)
			}
		})
	}
}

// An OPTIONAL id is optional and computed, the API's choice when left out;
// one neither REQUIRED nor OPTIONAL fails generation.
func TestClientChosenIds(t *testing.T) {
	files, failure := run(t, withField("CreateWidgetRequest", `name: "widget_id" number: 9 label: LABEL_OPTIONAL type: TYPE_STRING options { [google.api.field_behavior]: OPTIONAL }`))
	if failure != "" {
		t.Fatal(failure)
	}
	contains(t, "widget.gen.go", files["internal/services/widgetsv1/widget.gen.go"],
		`"widget_id": schema.StringAttribute{ MarkdownDescription: "The widget's id, the last segment of its name; left out, the API chooses it. Changing it replaces the widget.", Optional: true, Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), stringplanmodifier.RequiresReplaceIfConfigured()}, },`,
		`ClientID: func(m *widgetModel) types.String { return m.WidgetId },`,
		`IDAttribute: "widget_id",`,
		`Pattern: "projects/{project}/widgets/{widget}",`,
	)
	_, failure = run(t, withField("CreateWidgetRequest", `name: "widget_id" number: 9 label: LABEL_OPTIONAL type: TYPE_STRING options { [google.api.field_behavior]: IMMUTABLE }`))
	if want := "CreateWidget's widget_id is neither REQUIRED nor OPTIONAL"; !strings.Contains(failure, want) {
		t.Errorf("generation failed with %q, want %q", failure, want)
	}
}

// withComment gives the field name of the message to a leading comment.
func withComment(to, name, comment string) func(*descriptorpb.FileDescriptorProto) {
	return func(file *descriptorpb.FileDescriptorProto) {
		for i, m := range file.GetMessageType() {
			for j, f := range m.GetField() {
				if m.GetName() == to && f.GetName() == name {
					if file.SourceCodeInfo == nil {
						file.SourceCodeInfo = &descriptorpb.SourceCodeInfo{}
					}
					file.SourceCodeInfo.Location = append(file.SourceCodeInfo.Location, &descriptorpb.SourceCodeInfo_Location{
						Path: []int32{4, int32(i), 2, int32(j)}, Span: []int32{0, 0, 0}, LeadingComments: proto.String(" " + comment + "\n"),
					})
				}
			}
		}
	}
}

// The client-chosen id's description starts with its field's comment; a
// parent's variable doesn't count among the attributes the guard against
// replacing with the same id checks, as another parent is another name;
// a oneof's immutable member kept from the state does, by the plan.
func TestAClientChosenIdsDescriptionAndGuard(t *testing.T) {
	files, failure := run(t, func(file *descriptorpb.FileDescriptorProto) {
		withField("CreateWidgetRequest", `name: "widget_id" number: 9 label: LABEL_OPTIONAL type: TYPE_STRING options { [google.api.field_behavior]: REQUIRED }`)(file)
		withComment("CreateWidgetRequest", "widget_id", "Unique in the project, and never used again.")(file)
		withField("Widget", `name: "zone" number: 10 label: LABEL_OPTIONAL type: TYPE_STRING oneof_index: 0 options { [google.api.field_behavior]: IMMUTABLE }`)(file)
		withField("Widget", `name: "region" number: 11 label: LABEL_OPTIONAL type: TYPE_STRING oneof_index: 0 options { [google.api.field_behavior]: OPTIONAL }`)(file)
		withField("Widget", `name: "size" number: 12 label: LABEL_OPTIONAL type: TYPE_INT64 options { [google.api.field_behavior]: OPTIONAL [google.api.field_behavior]: IMMUTABLE }`)(file)
		message(file, "Widget").OneofDecl = []*descriptorpb.OneofDescriptorProto{{Name: proto.String("place")}}
	})
	if failure != "" {
		t.Fatal(failure)
	}
	widget := files["internal/services/widgetsv1/widget.gen.go"]
	contains(t, "widget.gen.go", widget,
		`MarkdownDescription: "Unique in the project, and never used again. The widget's id, the last segment of its name. Changing it replaces the widget."`,
		`Replaced: func(plan, state, config *widgetModel) []string { var replaced []string if !plan.Zone.Equal(state.Zone) { replaced = append(replaced, "zone") } if !config.Size.IsNull() && !plan.Size.Equal(state.Size) { replaced = append(replaced, "size") } return replaced },`,
	)
}

// A singleton's required field is sent, but neither owned nor unset.
func TestASingletonsRequiredFieldIsntOwned(t *testing.T) {
	files, failure := run(t, withSingleton(budget+` field { name: "contact" number: 3 label: LABEL_OPTIONAL type: TYPE_STRING options { [google.api.field_behavior]: REQUIRED } }`, getSettings, updateSettings))
	if failure != "" {
		t.Fatal(failure)
	}
	contains(t, "settings.gen.go", files["internal/services/widgetsv1/settings.gen.go"],
		`if framework.IsSet(plan.Contact) { mask = append(mask, "contact") }`,
		`Configured: func(config *settingsModel) []string { var fields []string if !config.Budget.IsNull() { fields = append(fields, "budget") } return fields },`,
	)
}

// A list's required number and enum filters are attributes too.
func TestAListsRequiredNumberAndEnumFilters(t *testing.T) {
	files, failure := run(t, func(file *descriptorpb.FileDescriptorProto) {
		file.EnumType = append(file.EnumType, &descriptorpb.EnumDescriptorProto{Name: proto.String("Kind"), Value: []*descriptorpb.EnumValueDescriptorProto{
			{Name: proto.String("KIND_UNSPECIFIED"), Number: proto.Int32(0)}, {Name: proto.String("ROUND"), Number: proto.Int32(1)},
		}})
		m := message(file, "ListWidgetsRequest")
		m.Field = append(m.Field,
			&descriptorpb.FieldDescriptorProto{Name: proto.String("size"), Number: proto.Int32(4), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_INT32.Enum(), Options: behaviors(annotations.FieldBehavior_REQUIRED)},
			&descriptorpb.FieldDescriptorProto{Name: proto.String("kind"), Number: proto.Int32(5), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_ENUM.Enum(), TypeName: proto.String(".test.widgets.v1.Kind"), Options: behaviors(annotations.FieldBehavior_REQUIRED)},
		)
	})
	if failure != "" {
		t.Fatal(failure)
	}
	contains(t, "widget.gen.go", files["internal/services/widgetsv1/widget.gen.go"],
		`"size": schema1.Int64Attribute{ MarkdownDescription: "", Required: true, Validators: []validator.Int64{framework.Int32()}, },`,
		`"kind": schema1.StringAttribute{ MarkdownDescription: "One of `+"`ROUND`"+`.", Required: true, Validators: []validator.String{framework.OneOf("ROUND")}, },`,
		`Size: int32(m.Size.ValueInt64()), Kind: v1.Kind(v1.Kind_value[m.Kind.ValueString()])}`,
	)
}

// A secret declared for a field the API hasn't, or that isn't an
// output-only string, fails generation; one of a package the API hasn't yet
// waits for it.
func TestSecretsAreCheckedAgainstTheAPI(t *testing.T) {
	for _, tc := range []struct {
		name   string
		secret secret
		want   string // empty: generation succeeds
	}{
		{"no such field", secret{"test.widgets.v1.Widget", "token"}, "secret token: no field test.widgets.v1.Widget.token"},
		{"no such message", secret{"test.widgets.v1.Gizmo", "token"}, "secret token: no field test.widgets.v1.Gizmo.token"},
		{"a message nested in one", secret{"test.widgets.v1.Widget.Part", "token"}, "secret token: no field test.widgets.v1.Widget.Part.token"},
		{"a settable field", secret{"test.widgets.v1.Widget", "name"}, "secret name: the field isn't an output-only string"},
		{"a package the API hasn't yet", secret{"test.gizmos.v1.Gizmo", "token"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			saved := secrets
			secrets = []secret{tc.secret}
			t.Cleanup(func() { secrets = saved })
			_, failure := run(t, nil)
			if tc.want == "" && failure != "" || !strings.Contains(failure, tc.want) {
				t.Errorf("generation failed with %q, want %q", failure, tc.want)
			}
		})
	}
}

// createGadget creates gadgets, which the API never deletes.
const createGadget = `name: "CreateGadget" input_type: ".test.widgets.v1.NameRequest" output_type: ".test.widgets.v1.Gadget"`

// A create without a delete fails generation: Terraform could create the
// resource but never destroy it. Declared created outside Terraform, the
// type is read only, by its data source.
func TestATypeCreatedOutsideTerraformIsReadOnly(t *testing.T) {
	_, failure := run(t, withMethods(createGadget))
	if want := "Gadget: CreateGadget without DeleteGadget, and not declared created outside Terraform"; !strings.Contains(failure, want) {
		t.Errorf("generation failed with %q, want %q", failure, want)
	}
	saved := createdOutside
	createdOutside = []outside{{"test.widgets.v1.Gadget", "a gadget is never deleted"}}
	t.Cleanup(func() { createdOutside = saved })
	files, failure := run(t, withMethods(createGadget))
	if failure != "" {
		t.Fatal(failure)
	}
	services := files["internal/services/widgetsv1/services.gen.go"]
	contains(t, "services.gen.go", services, "framework.NewDataSource(gadgetDataSource()),")
	if strings.Contains(services, "gadgetResource") {
		t.Error("a type created outside Terraform is a resource")
	}
}

// A type declared created outside Terraform that the API hasn't, doesn't
// create or deletes fails generation; one of a package the API hasn't yet
// waits for it.
func TestTypesCreatedOutsideAreCheckedAgainstTheAPI(t *testing.T) {
	for _, tc := range []struct {
		name     string
		resource protoreflect.FullName
		change   func(*descriptorpb.FileDescriptorProto)
		want     string // empty: generation succeeds
	}{
		{"no such type", "test.widgets.v1.Gizmo", nil, "created outside Terraform: no resource type test.widgets.v1.Gizmo"},
		{"deleted", "test.widgets.v1.Widget", nil, "Widget: declared created outside Terraform, but DeleteWidget deletes it, so it can be a resource"},
		{"not created", "test.widgets.v1.Gadget", nil, "Gadget: declared created outside Terraform, but there is no CreateGadget"},
		{"a package the API hasn't yet", "test.gizmos.v1.Gizmo", nil, ""},
		{"created", "test.widgets.v1.Gadget", withMethods(createGadget), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			saved := createdOutside
			createdOutside = []outside{{tc.resource, "a test"}}
			t.Cleanup(func() { createdOutside = saved })
			_, failure := run(t, tc.change)
			if tc.want == "" && failure != "" || !strings.Contains(failure, tc.want) {
				t.Errorf("generation failed with %q, want %q", failure, tc.want)
			}
		})
	}
}

// widgetToken is an output-only string field of a widget, which its create
// answers with.
const widgetToken = `name: "token" number: 9 label: LABEL_OPTIONAL type: TYPE_STRING options { [google.api.field_behavior]: OUTPUT_ONLY }`

// A type declared a credential type, whose create answers with a
// credential, is never created, changed or deleted: it is read only, by
// its data sources, which leave the credential out.
func TestACredentialTypeIsReadOnlyAndItsCredentialIsLeftOut(t *testing.T) {
	saved := credentials
	credentials = []credential{{"test.widgets.v1.Widget", "token", "a test", false}}
	t.Cleanup(func() { credentials = saved })
	files, failure := run(t, withField("Widget", widgetToken))
	if failure != "" {
		t.Fatal(failure)
	}
	services := files["internal/services/widgetsv1/services.gen.go"]
	contains(t, "services.gen.go", services,
		"framework.NewDataSource(widgetDataSource()),",
		"framework.NewListDataSource(widgetListDataSource()),")
	if strings.Contains(services, "widgetResource") {
		t.Error("a credential type is a resource")
	}
	code := files["internal/services/widgetsv1/widget.gen.go"]
	for _, absent := range []string{`"token"`, "CreateWidget", "UpdateWidget", "DeleteWidget"} {
		if strings.Contains(code, absent) {
			t.Errorf("widget.gen.go has %s", absent)
		}
	}
}

// A credential type that the API hasn't, doesn't create, or whose field
// is missing or isn't an output-only string fails generation; one of a
// package the API hasn't yet waits for it.
func TestCredentialTypesAreCheckedAgainstTheAPI(t *testing.T) {
	const settable = `name: "token" number: 9 label: LABEL_OPTIONAL type: TYPE_STRING options { [google.api.field_behavior]: OPTIONAL }`
	for _, tc := range []struct {
		name   string
		c      credential
		change func(*descriptorpb.FileDescriptorProto)
		want   string // empty: generation succeeds
	}{
		{"no such type", credential{"test.widgets.v1.Gizmo", "token", "a test", false}, nil, "credential type: no resource type test.widgets.v1.Gizmo"},
		{"not created", credential{"test.widgets.v1.Gadget", "token", "a test", false}, nil, "Gadget: declared a credential type, but there is no CreateGadget"},
		{"no such field", credential{"test.widgets.v1.Widget", "token", "a test", false}, nil, "Widget: declared a credential type, but there is no field token"},
		{"a settable field", credential{"test.widgets.v1.Widget", "token", "a test", false}, withField("Widget", settable), "Widget: declared a credential type, but its field token isn't an output-only string"},
		{"a package the API hasn't yet", credential{"test.gizmos.v1.Gizmo", "token", "a test", false}, nil, ""},
		{"ahead of the API", credential{"test.widgets.v1.Gizmo", "token", "a test", true}, nil, ""},
		{"ahead, but the type is there without the field", credential{"test.widgets.v1.Widget", "token", "a test", true}, nil, "Widget: declared a credential type, but there is no field token"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			saved := credentials
			credentials = []credential{tc.c}
			t.Cleanup(func() { credentials = saved })
			_, failure := run(t, tc.change)
			if tc.want == "" && failure != "" || !strings.Contains(failure, tc.want) {
				t.Errorf("generation failed with %q, want %q", failure, tc.want)
			}
		})
	}
}

// The API refuses a create repeated with its request id where the answer
// carries a secret, which only the first one does; it answers any other
// with the resource.
func TestAResourceWithASecretRefusesReplays(t *testing.T) {
	files, failure := run(t, nil)
	if failure != "" {
		t.Fatal(failure)
	}
	if code := files["internal/services/widgetsv1/widget.gen.go"]; strings.Contains(code, "RefusesReplays") {
		t.Error("a widget without a secret refuses replays")
	}
	saved := secrets
	secrets = []secret{{"test.widgets.v1.Widget", "token"}}
	t.Cleanup(func() { secrets = saved })
	files, failure = run(t, withField("Widget", `name: "token" number: 9 label: LABEL_OPTIONAL type: TYPE_STRING options { [google.api.field_behavior]: OUTPUT_ONLY }`))
	if failure != "" {
		t.Fatal(failure)
	}
	contains(t, "widget.gen.go", files["internal/services/widgetsv1/widget.gen.go"], "RefusesReplays: true,")
}

func TestUnsupportedFieldsFailGeneration(t *testing.T) {
	const optional = `options { [google.api.field_behavior]: OPTIONAL }`
	for _, tc := range []struct {
		name   string
		change func(*descriptorpb.FileDescriptorProto)
		want   string
	}{
		{
			name:   "repeated doubles",
			change: withField("Gadget", `name: "sizes" number: 9 label: LABEL_REPEATED type: TYPE_DOUBLE options { [google.api.field_behavior]: OUTPUT_ONLY }`),
			want:   "Gadget: field sizes: repeated double fields aren't supported yet",
		},
		{
			name: "a map of strings to numbers",
			change: withField("Widget", `name: "sizes" number: 9 label: LABEL_REPEATED type: TYPE_MESSAGE type_name: ".test.widgets.v1.Widget.SizesEntry" `+optional,
				`name: "SizesEntry" options { map_entry: true }
				 field { name: "key" number: 1 label: LABEL_OPTIONAL type: TYPE_STRING }
				 field { name: "value" number: 2 label: LABEL_OPTIONAL type: TYPE_INT32 }`),
			want: "Widget: field sizes: maps of strings to int32 aren't supported yet, only to strings and messages",
		},
		{
			name: "a map keyed by numbers",
			change: withField("Widget", `name: "sizes" number: 9 label: LABEL_REPEATED type: TYPE_MESSAGE type_name: ".test.widgets.v1.Widget.SizesEntry" `+optional,
				`name: "SizesEntry" options { map_entry: true }
				 field { name: "key" number: 1 label: LABEL_OPTIONAL type: TYPE_INT32 }
				 field { name: "value" number: 2 label: LABEL_OPTIONAL type: TYPE_STRING }`),
			want: "Widget: field sizes: only maps keyed by strings are supported",
		},
		{
			name:   "an unordered field that isn't repeated",
			change: withField("Widget", `name: "owner" number: 9 label: LABEL_OPTIONAL type: TYPE_STRING options { [google.api.field_behavior]: OPTIONAL [google.api.field_behavior]: UNORDERED_LIST }`),
			want:   "Widget: field owner: UNORDERED_LIST on a field that isn't repeated",
		},
		{
			name: "an output-only field of a set's elements",
			change: withField("Widget", `name: "ports" number: 9 label: LABEL_REPEATED type: TYPE_MESSAGE type_name: ".test.widgets.v1.Port" options { [google.api.field_behavior]: OPTIONAL [google.api.field_behavior]: UNORDERED_LIST }`,
				`name: "Port" field { name: "id" number: 1 label: LABEL_OPTIONAL type: TYPE_STRING options { [google.api.field_behavior]: OUTPUT_ONLY } }`),
			want: "Widget: field ports: Port: field id: a field of an UNORDERED_LIST element can't be OUTPUT_ONLY",
		},
		{
			name: "an immutable field of a set's elements",
			change: withField("Widget", `name: "ports" number: 9 label: LABEL_REPEATED type: TYPE_MESSAGE type_name: ".test.widgets.v1.Port" options { [google.api.field_behavior]: OPTIONAL [google.api.field_behavior]: UNORDERED_LIST }`,
				`name: "Port" field { name: "number" number: 1 label: LABEL_OPTIONAL type: TYPE_INT32 options { [google.api.field_behavior]: REQUIRED [google.api.field_behavior]: IMMUTABLE } }`),
			want: "Widget: field ports: Port: field number: a field of a repeated or map field's elements can't be IMMUTABLE: an element has no identity",
		},
		{
			name: "an immutable field in an immutable set's elements",
			change: withField("Widget", `name: "ports" number: 9 label: LABEL_REPEATED type: TYPE_MESSAGE type_name: ".test.widgets.v1.Port" options { [google.api.field_behavior]: IMMUTABLE [google.api.field_behavior]: UNORDERED_LIST }`,
				`name: "Port" field { name: "number" number: 1 label: LABEL_OPTIONAL type: TYPE_INT32 options { [google.api.field_behavior]: IMMUTABLE } }`),
			want: "Widget: field ports: Port: field number: a field of a repeated or map field's elements can't be IMMUTABLE",
		},
		{
			name: "a field with presence in a list's elements",
			change: withField("Widget", `name: "windows" number: 9 label: LABEL_REPEATED type: TYPE_MESSAGE type_name: ".test.widgets.v1.Window" `+optional,
				`name: "Window" field { name: "weight" number: 1 label: LABEL_OPTIONAL type: TYPE_INT32 oneof_index: 0 proto3_optional: true `+optional+` } oneof_decl { name: "_weight" }`),
			want: "Widget: field windows: Window: field weight: a field with explicit presence (proto3 optional) can't be in a list's elements",
		},
		{
			name: "an immutable field the API chooses in a list's elements",
			change: withField("Widget", `name: "rules" number: 9 label: LABEL_REPEATED type: TYPE_MESSAGE type_name: ".test.widgets.v1.Rule" `+optional,
				`name: "Rule" field { name: "zone" number: 1 label: LABEL_OPTIONAL type: TYPE_STRING options { [google.api.field_behavior]: IMMUTABLE } }`),
			want: "Widget: field rules: Rule: field zone: a field of a repeated or map field's elements can't be IMMUTABLE",
		},
		{
			name: "a required immutable field in a list's elements",
			change: withField("Widget", `name: "routes" number: 9 label: LABEL_REPEATED type: TYPE_MESSAGE type_name: ".test.widgets.v1.Route" `+optional,
				`name: "Route" field { name: "dest" number: 1 label: LABEL_OPTIONAL type: TYPE_STRING options { [google.api.field_behavior]: REQUIRED [google.api.field_behavior]: IMMUTABLE } }`),
			want: "Widget: field routes: Route: field dest: a field of a repeated or map field's elements can't be IMMUTABLE",
		},
		{
			name: "an immutable field in a map's values, a level down",
			change: withField("Widget", `name: "routes" number: 9 label: LABEL_REPEATED type: TYPE_MESSAGE type_name: ".test.widgets.v1.Widget.RoutesEntry" `+optional,
				`name: "RoutesEntry" options { map_entry: true }
				 field { name: "key" number: 1 label: LABEL_OPTIONAL type: TYPE_STRING }
				 field { name: "value" number: 2 label: LABEL_OPTIONAL type: TYPE_MESSAGE type_name: ".test.widgets.v1.Route" }`,
				`name: "Route" field { name: "via" number: 1 label: LABEL_OPTIONAL type: TYPE_MESSAGE type_name: ".test.widgets.v1.Hop" `+optional+` }`,
				`name: "Hop" field { name: "metric" number: 1 label: LABEL_OPTIONAL type: TYPE_INT32 options { [google.api.field_behavior]: IMMUTABLE } }`),
			want: "Widget: field routes: Route: field via: Hop: field metric: a field of a repeated or map field's elements can't be IMMUTABLE",
		},
		{
			name: "a nested message's identifier",
			change: withField("Widget", `name: "spec" number: 9 label: LABEL_OPTIONAL type: TYPE_MESSAGE type_name: ".test.widgets.v1.Spec" `+optional,
				`name: "Spec" field { name: "name" number: 1 label: LABEL_OPTIONAL type: TYPE_STRING options { [google.api.field_behavior]: IDENTIFIER } }`),
			want: "Widget: field spec: Spec: field name: a nested message's field can't be an IDENTIFIER",
		},
		{
			name:   "a google.protobuf message that has no string form",
			change: withField("Widget", `name: "mask" number: 9 label: LABEL_OPTIONAL type: TYPE_MESSAGE type_name: ".google.protobuf.FieldMask" `+optional),
			want:   "Widget: field mask: google.protobuf.FieldMask fields aren't supported yet, of google.protobuf only Timestamp, Duration, Struct, Value and ListValue",
		},
		{
			name:   "another package's message",
			change: withField("Widget", `name: "op" number: 9 label: LABEL_OPTIONAL type: TYPE_MESSAGE type_name: ".google.longrunning.Operation" `+optional),
			want:   "Widget: field op: google.longrunning.Operation is another package's message, which isn't supported yet",
		},
		{
			name: "repeated timestamps",
			change: func(file *descriptorpb.FileDescriptorProto) {
				file.Dependency = append(file.Dependency, "google/protobuf/timestamp.proto")
				withField("Widget", `name: "times" number: 9 label: LABEL_REPEATED type: TYPE_MESSAGE type_name: ".google.protobuf.Timestamp" `+optional)(file)
			},
			want: "Widget: field times: repeated google.protobuf.Timestamp fields aren't supported yet",
		},
		{
			name: "a settable field of a message holding itself",
			change: withField("Widget", `name: "tree" number: 9 label: LABEL_OPTIONAL type: TYPE_MESSAGE type_name: ".test.widgets.v1.Tree" `+optional,
				`name: "Tree" field { name: "children" number: 1 label: LABEL_REPEATED type: TYPE_MESSAGE type_name: ".test.widgets.v1.Tree" options { [google.api.field_behavior]: OPTIONAL } }`),
			want: "Widget: field tree: Tree: field children: test.widgets.v1.Tree holds itself, which a Terraform schema can't describe: such a field is supported only as output only, as a JSON string",
		},
		{
			name: "a list request's required repeated field",
			change: func(file *descriptorpb.FileDescriptorProto) {
				m := message(file, "ListWidgetsRequest")
				m.Field = append(m.Field, &descriptorpb.FieldDescriptorProto{
					Name: proto.String("owners"), Number: proto.Int32(4),
					Label: descriptorpb.FieldDescriptorProto_LABEL_REPEATED.Enum(), Type: descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
					Options: behaviors(annotations.FieldBehavior_REQUIRED),
				})
			},
			want: "Widget: ListWidgets's request field owners is required, and only a required string, number, boolean or enum is supported",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, failure := run(t, tc.change)
			if !strings.Contains(failure, tc.want) {
				t.Errorf("generation failed with %q, want %q", failure, tc.want)
			}
		})
	}
}

// Struct, Value and ListValue fields are JSON strings, here output only and
// nested in repeated messages.
func TestJSONFieldsAreStrings(t *testing.T) {
	for _, tc := range []struct{ kind, description string }{
		{"Struct", "A JSON object, as `jsonencode` writes it and `jsondecode` reads it."},
		{"Value", "A JSON value of any type, as `jsonencode` writes it and `jsondecode` reads it."},
		{"ListValue", "A JSON array, as `jsonencode` writes it and `jsondecode` reads it."},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			files, failure := run(t, func(file *descriptorpb.FileDescriptorProto) {
				file.Dependency = append(file.Dependency, "google/protobuf/struct.proto")
				withField("Widget", `name: "schemas" number: 9 label: LABEL_REPEATED type: TYPE_MESSAGE type_name: ".test.widgets.v1.Schema" options { [google.api.field_behavior]: OUTPUT_ONLY }`,
					`name: "Schema" field { name: "fields" number: 1 label: LABEL_REPEATED type: TYPE_MESSAGE type_name: ".test.widgets.v1.Field" options { [google.api.field_behavior]: OUTPUT_ONLY } }`,
					`name: "Field" field { name: "default_value" number: 1 label: LABEL_OPTIONAL type: TYPE_MESSAGE type_name: ".google.protobuf.`+tc.kind+`" options { [google.api.field_behavior]: OUTPUT_ONLY } }`)(file)
			})
			if failure != "" {
				t.Fatal(failure)
			}
			contains(t, "widget.gen.go", files["internal/services/widgetsv1/widget.gen.go"],
				`"default_value": schema.StringAttribute{ MarkdownDescription: `+strconv.Quote(tc.description)+`, Computed: true, },`,
				`"default_value": framework.`+tc.kind+`(p.GetDefaultValue(), types.StringNull()),`,
			)
		})
	}
}

// An output-only field closing a cycle of messages is a JSON string, here
// nested in repeated messages: a singular field closing it through a oneof,
// a repeated one and a map.
func TestAFieldClosingACycleIsAString(t *testing.T) {
	const output = ` options { [google.api.field_behavior]: OUTPUT_ONLY }`
	message := func(name string, number int, rest string) string {
		return `name: "` + name + `" number: ` + strconv.Itoa(number) + ` label: LABEL_OPTIONAL type: TYPE_MESSAGE type_name: ".test.widgets.v1.` + rest + output
	}
	files, failure := run(t, withField("Widget", `name: "schemas" number: 9 label: LABEL_REPEATED type: TYPE_MESSAGE type_name: ".test.widgets.v1.Schema"`+output,
		`name: "Schema" field { name: "fields" number: 1 label: LABEL_REPEATED type: TYPE_MESSAGE type_name: ".test.widgets.v1.Field"`+output+` }`,
		`name: "Field" field { `+message("type", 1, `Type"`)+` }`,
		`name: "Type" oneof_decl { name: "kind" }
		 field { `+message("list_type", 1, `ListType" oneof_index: 0`)+` }
		 field { `+message("object_type", 2, `ObjectType" oneof_index: 0`)+` }
		 field { `+message("map_type", 3, `MapType" oneof_index: 0`)+` }`,
		`name: "ListType" field { `+message("element", 1, `Type"`)+` }`,
		`name: "ObjectType" field { name: "fields" number: 1 label: LABEL_REPEATED type: TYPE_MESSAGE type_name: ".test.widgets.v1.Field"`+output+` }`,
		`name: "MapType" nested_type { name: "ValuesEntry" options { map_entry: true }
		   field { name: "key" number: 1 label: LABEL_OPTIONAL type: TYPE_STRING }
		   field { name: "value" number: 2 label: LABEL_OPTIONAL type: TYPE_MESSAGE type_name: ".test.widgets.v1.Type" } }
		 field { name: "values" number: 1 label: LABEL_REPEATED type: TYPE_MESSAGE type_name: ".test.widgets.v1.MapType.ValuesEntry"`+output+` }`))
	if failure != "" {
		t.Fatal(failure)
	}
	// The resource's and the data source's, in one file.
	contains(t, "widget.gen.go", files["internal/services/widgetsv1/widget.gen.go"],
		`"element": schema.StringAttribute{ MarkdownDescription: "The message's JSON, as `+"`jsondecode`"+` reads it.", Computed: true, },`,
		`"element": framework.MessageJSON(p.GetElement()),`,
		`"fields": schema.StringAttribute{ MarkdownDescription: "The list's JSON, an array of its messages, as `+"`jsondecode`"+` reads it.", Computed: true, },`,
		`"fields": framework.MessageListJSON(p.GetFields()),`,
		`"values": framework.MessageMapJSON(p.GetValues()),`,
	)
}

// withMember gives Widget a required, immutable string field member.
var withMember = withField("Widget", `name: "member" number: 9 label: LABEL_OPTIONAL type: TYPE_STRING options { [google.api.field_behavior]: REQUIRED [google.api.field_behavior]: IMMUTABLE }`)

// A spelled field replaces the resource only when it names something
// else, and the framework keeps its configured value.
func TestASpelledFieldIsReplacedOnlyWhenItNamesSomethingElse(t *testing.T) {
	saved := spellings
	spellings = []spelling{{resource: "test.widgets.v1.Widget", field: "member", framework: "DomainSpelling", doc: "Spelled."}}
	t.Cleanup(func() { spellings = saved })
	files, failure := run(t, withMember)
	if failure != "" {
		t.Fatal(failure)
	}
	contains(t, "widget.gen.go", files["internal/services/widgetsv1/widget.gen.go"],
		`"member": schema.StringAttribute{ MarkdownDescription: "Spelled.", Required: true, PlanModifiers: []planmodifier.String{framework.StringReplaceSpelled(framework.DomainSpelling)}, },`,
		`Spelled: []framework.Spelled[widgetModel]{ { Attribute: "member", Spelling: framework.DomainSpelling, Value: func(m *widgetModel) *types.String { return &m.Member }, }, },`,
	)
	// The list data source's item isn't.
	contains(t, "widget.gen.go", files["internal/services/widgetsv1/widget.gen.go"],
		`"member": schema1.StringAttribute{ MarkdownDescription: "", Computed: true, },`,
	)
}

// A spelling declared for a field the API hasn't, or that isn't a
// required, immutable string, fails generation; one of a package the API
// hasn't yet waits for it.
func TestSpellingsAreCheckedAgainstTheAPI(t *testing.T) {
	for _, tc := range []struct {
		name     string
		spelling spelling
		want     string // empty: generation succeeds
	}{
		{"no such field", spelling{resource: "test.widgets.v1.Widget", field: "owner"}, "spelling owner: no field test.widgets.v1.Widget.owner"},
		{"an output-only field", spelling{resource: "test.widgets.v1.Widget", field: "aliases"}, "spelling aliases: the field isn't a REQUIRED, IMMUTABLE string"},
		{"a package the API hasn't yet", spelling{resource: "test.gizmos.v1.Gizmo", field: "member"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			saved := spellings
			spellings = []spelling{tc.spelling}
			t.Cleanup(func() { spellings = saved })
			_, failure := run(t, withMember)
			if tc.want == "" && failure != "" || !strings.Contains(failure, tc.want) {
				t.Errorf("generation failed with %q, want %q", failure, tc.want)
			}
		})
	}
}

// A fixed value declared for a field or a oneof's member the API hasn't
// fails generation, as does one for a field an update can't change; one of
// a package the API hasn't yet waits for it.
func TestFixedValuesAreCheckedAgainstTheAPI(t *testing.T) {
	for _, tc := range []struct {
		name  string
		fixed fixedValue
		want  string // empty: generation succeeds
	}{
		{"no such field", fixedValue{resource: "test.widgets.v1.Widget", field: "owner"}, "fixed value owner: no field test.widgets.v1.Widget.owner"},
		{"an immutable field", fixedValue{resource: "test.widgets.v1.Widget", field: "member"}, "fixed value member: the field isn't an optional and computed attribute an update can change"},
		{"a package the API hasn't yet", fixedValue{resource: "test.gizmos.v1.Gizmo", field: "member"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			saved := fixedValues
			fixedValues = []fixedValue{tc.fixed}
			t.Cleanup(func() { fixedValues = saved })
			_, failure := run(t, withMember)
			if tc.want == "" && failure != "" || !strings.Contains(failure, tc.want) {
				t.Errorf("generation failed with %q, want %q", failure, tc.want)
			}
		})
	}
}

// A wait declared for a resource or a state field the API hasn't fails
// generation; one of a package the API
// hasn't yet waits for it.
func TestUpdateWaitsAreCheckedAgainstTheAPI(t *testing.T) {
	for _, tc := range []struct {
		name string
		wait updateWait
		want string // empty: generation succeeds
	}{
		{"no such resource", updateWait{resource: "test.widgets.v1.Gadget"}, "update wait: no resource type test.widgets.v1.Gadget"},
		{"no such state field", updateWait{resource: "test.widgets.v1.Widget", state: "phase"}, "update wait: test.widgets.v1.Widget has no enum field phase"},
		{"a package the API hasn't yet", updateWait{resource: "test.gizmos.v1.Gizmo"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			saved := updateWaits
			updateWaits = []updateWait{tc.wait}
			t.Cleanup(func() { updateWaits = saved })
			_, failure := run(t, withMember)
			if tc.want == "" && failure != "" || !strings.Contains(failure, tc.want) {
				t.Errorf("generation failed with %q, want %q", failure, tc.want)
			}
		})
	}
}

// A chosen value declared for a field the API hasn't, or one that isn't a
// mutable OPTIONAL string, fails generation; one of a package the API hasn't
// yet waits for it.
func TestChosenValuesAreCheckedAgainstTheAPI(t *testing.T) {
	for _, tc := range []struct {
		name   string
		chosen chosenValue
		want   string // empty: generation succeeds
	}{
		{"no such field", chosenValue{resource: "test.widgets.v1.Widget", field: "owner"}, "chosen value owner: no field test.widgets.v1.Widget.owner"},
		{"an immutable field", chosenValue{resource: "test.widgets.v1.Widget", field: "member"}, "chosen value member: the field isn't a mutable OPTIONAL string"},
		{"a package the API hasn't yet", chosenValue{resource: "test.gizmos.v1.Gizmo", field: "member"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			saved := chosenValues
			chosenValues = []chosenValue{tc.chosen}
			t.Cleanup(func() { chosenValues = saved })
			_, failure := run(t, withMember)
			if tc.want == "" && failure != "" || !strings.Contains(failure, tc.want) {
				t.Errorf("generation failed with %q, want %q", failure, tc.want)
			}
		})
	}
}

// polishWidget is a custom method no resource or data source calls.
const polishWidget = `name: "PolishWidget" input_type: ".test.widgets.v1.NameRequest" output_type: ".test.widgets.v1.Widget"`

// A method no resource or data source calls fails generation, unless it is
// declared not managed by Terraform, with its reason.
func TestAMethodNothingCallsFailsGeneration(t *testing.T) {
	_, failure := run(t, withMethods(polishWidget))
	if want := "test.widgets.v1.WidgetService.PolishWidget: no resource or data source calls it, and it isn't declared not managed by Terraform"; !strings.Contains(failure, want) {
		t.Errorf("generation failed with %q, want %q", failure, want)
	}
	saved := methodsNotManaged
	methodsNotManaged = []notManaged{{"test.widgets.v1.WidgetService.PolishWidget", "a polish is an action", false}}
	t.Cleanup(func() { methodsNotManaged = saved })
	if _, failure := run(t, withMethods(polishWidget)); failure != "" {
		t.Error(failure)
	}
}

// A method declared not managed that the API hasn't, or that a resource or
// data source calls, fails generation; one of a package the API hasn't yet
// waits for it.
func TestMethodsNotManagedAreCheckedAgainstTheAPI(t *testing.T) {
	for _, tc := range []struct {
		name   string
		method protoreflect.FullName
		want   string // empty: generation succeeds
		ahead  bool
	}{
		{"no such method", "test.widgets.v1.WidgetService.PolishWidget", "not managed by Terraform: no method test.widgets.v1.WidgetService.PolishWidget", false},
		{"called by a resource", "test.widgets.v1.WidgetService.UpdateWidget", "test.widgets.v1.WidgetService.UpdateWidget is declared not managed by Terraform, but a resource or data source calls it", false},
		{"called by a data source", "test.widgets.v1.WidgetService.GetGadget", "test.widgets.v1.WidgetService.GetGadget is declared not managed by Terraform, but a resource or data source calls it", false},
		{"a package the API hasn't yet", "test.gizmos.v1.GizmoService.PolishGizmo", "", false},
		{"ahead of the API", "test.widgets.v1.WidgetService.PolishWidget", "", true},
		{"ahead, but called by a resource", "test.widgets.v1.WidgetService.UpdateWidget", "test.widgets.v1.WidgetService.UpdateWidget is declared not managed by Terraform, but a resource or data source calls it", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			saved := methodsNotManaged
			methodsNotManaged = []notManaged{{tc.method, "a test", tc.ahead}}
			t.Cleanup(func() { methodsNotManaged = saved })
			_, failure := run(t, nil)
			if tc.want == "" && failure != "" || !strings.Contains(failure, tc.want) {
				t.Errorf("generation failed with %q, want %q", failure, tc.want)
			}
		})
	}
}

// An update of a type that is read only, such as a type created outside
// Terraform, is called by nothing.
func TestAReadOnlyTypesUpdateIsCalledByNothing(t *testing.T) {
	saved := createdOutside
	createdOutside = []outside{{"test.widgets.v1.Gadget", "a gadget is never deleted"}}
	t.Cleanup(func() { createdOutside = saved })
	_, failure := run(t, withMethods(createGadget, `name: "UpdateGadget" input_type: ".test.widgets.v1.NameRequest" output_type: ".test.widgets.v1.Gadget"`))
	if want := "test.widgets.v1.WidgetService.UpdateGadget: no resource or data source calls it"; !strings.Contains(failure, want) {
		t.Errorf("generation failed with %q, want %q", failure, want)
	}
}

// A resource's id is its full name, on its service's host, and a state
// written before that is upgraded; a data source has an id too.
func TestTheIdIsTheFullResourceName(t *testing.T) {
	files, failure := run(t, nil)
	if failure != "" {
		t.Fatal(failure)
	}
	widget := files["internal/services/widgetsv1/widget.gen.go"]
	contains(t, "widget.gen.go", widget,
		"id, err := framework.FullName(\"widgets\", p.GetName()) if err != nil { return err } m.ID = id",
		`Service: "widgets",`,
		"`//widgets.origincloudapis.eu/projects/{project}/widgets/{widget}`",
	)
	gadget := files["internal/services/widgetsv1/gadget.gen.go"]
	contains(t, "gadget.gen.go", gadget,
		"type gadgetModel struct { ID types.String `tfsdk:\"id\"`",
		"id, err := framework.FullName(\"widgets\", p.GetName())",
	)
	if strings.Contains(widget, `tfsdk:"urn"`) || strings.Contains(gadget, `tfsdk:"urn"`) {
		t.Error("a urn is generated")
	}
}

// A settable string that refers to a resource takes its full name: a
// relative one is refused at the plan, before it could replace anything.
func TestAReferenceIsValidatedAsAFullName(t *testing.T) {
	files, failure := run(t, func(file *descriptorpb.FileDescriptorProto) {
		withField("Widget", `name: "gadget" number: 9 label: LABEL_OPTIONAL type: TYPE_STRING options { [google.api.field_behavior]: OPTIONAL [google.api.resource_reference]: { type: "widgets.origincloudapis.eu/Gadget" } }`)(file)
		withField("Widget", `name: "owner" number: 10 label: LABEL_OPTIONAL type: TYPE_STRING options { [google.api.field_behavior]: OPTIONAL [google.api.resource_reference]: { type: "*" } }`)(file)
		withField("Widget", `name: "peers" number: 11 label: LABEL_REPEATED type: TYPE_STRING options { [google.api.field_behavior]: OPTIONAL [google.api.resource_reference]: { type: "other.origincloudapis.eu/Peer" } }`)(file)
		withField("Widget", `name: "label" number: 12 label: LABEL_OPTIONAL type: TYPE_STRING options { [google.api.field_behavior]: OPTIONAL }`)(file)
	})
	if failure != "" {
		t.Fatal(failure)
	}
	widget := files["internal/services/widgetsv1/widget.gen.go"]
	contains(t, "widget.gen.go", widget,
		`"gadget": schema.StringAttribute{`,
		`"owner": schema.StringAttribute{`,
		`Validators: []validator.String{framework.FullNameReference()},`,
		`Validators: []validator.List{framework.ElementCheck{FullNames: true}},`,
		// For the upgrade of a state that held them relative: those of a
		// type, not of any.
		`References: map[string]string{"gadget": "widgets"},`,
	)
	if n := strings.Count(widget, "framework.FullNameReference()"); n != 2 {
		t.Errorf("%d references are validated, want 2 (gadget and owner, not label)", n)
	}
}

// A resource the API renamed takes the state of the old type, when a moved
// block says so; a rename declared for a type the API doesn't have fails
// generation.
func TestARenamedResourceTakesTheStateOfTheTypeItReplaces(t *testing.T) {
	files, failure := run(t, nil)
	if failure != "" {
		t.Fatal(failure)
	}
	if code := files["internal/services/widgetsv1/widget.gen.go"]; strings.Contains(code, "MovedFrom") {
		t.Error("a widget moved from nothing")
	}
	saved := moves
	t.Cleanup(func() { moves = saved })
	moves = []move{{
		resource:   "test.widgets.v1.Widget",
		typeName:   "_widgets_gizmo",
		attributes: map[string]string{"size": "label"},
		segments:   map[string]string{"gizmos": "widgets"},
	}}
	movesFound = map[protoreflect.FullName]bool{}
	files, failure = run(t, nil)
	if failure != "" {
		t.Fatal(failure)
	}
	code := files["internal/services/widgetsv1/widget.gen.go"]
	contains(t, "widget.gen.go", code, `"_widgets_gizmo"`)
	contains(t, "widget.gen.go", code, `map[string]string{"size": "label"}`)
	contains(t, "widget.gen.go", code, `map[string]string{"gizmos": "widgets"}`)

	moves = []move{{resource: "test.widgets.v1.Missing", typeName: "_widgets_old"}}
	movesFound = map[protoreflect.FullName]bool{}
	if _, failure := run(t, nil); !strings.Contains(failure, "no resource type test.widgets.v1.Missing") {
		t.Errorf("failed with %q", failure)
	}
}

// A revision or a launch declared for a type the API doesn't have fails
// generation, as does a revised field that isn't a required, immutable
// message.
func TestRevisionsAndLaunchesAreCheckedAgainstTheAPI(t *testing.T) {
	savedRevisions, savedLaunches := revisions, launches
	t.Cleanup(func() { revisions, launches = savedRevisions, savedLaunches })
	reset := func() {
		revisionsFound, launchesFound = map[protoreflect.FullName]bool{}, map[protoreflect.FullName]bool{}
	}

	reset()
	revisions = []revision{{resource: "test.widgets.v1.Missing", field: "a", follows: "b", newest: "c", create: "CreateX", list: "ListX"}}
	if _, failure := run(t, nil); !strings.Contains(failure, "revised: no resource type test.widgets.v1.Missing") {
		t.Errorf("a missing revision failed with %q", failure)
	}

	reset()
	revisions = nil
	launches = []launch{{resource: "test.widgets.v1.Missing", method: "LaunchX", template: "t", data: "d"}}
	if _, failure := run(t, nil); !strings.Contains(failure, "launched: no resource type test.widgets.v1.Missing") {
		t.Errorf("a missing launch failed with %q", failure)
	}

	// A resource that has the declared fields, but not as a revision: a
	// widget's label is a string, not a message.
	reset()
	launches = nil
	revisions = []revision{{resource: "test.widgets.v1.Widget", field: "name", follows: "aliases", newest: "aliases", create: "CreateWidget", list: "ListWidgets"}}
	if _, failure := run(t, nil); !strings.Contains(failure, "name isn't a REQUIRED, IMMUTABLE message") {
		t.Errorf("a revised field that isn't a message failed with %q", failure)
	}
}

// withLaunch makes Widget a launch, with the field key_pair of the given
// behaviours, and declares it one that may be required or optional.
func withLaunch(t *testing.T, behaviors string, optionalDocs map[protoreflect.Name]string) func(*descriptorpb.FileDescriptorProto) {
	saved := launches
	launches = []launch{{
		resource: "test.widgets.v1.Widget", method: "LaunchWidget", template: "launch_template", data: "launch_template_data",
		requiredWithout: []protoreflect.Name{"key_pair"}, optionalDocs: optionalDocs, overrides: "widgetLaunchOverrides",
	}}
	launchesFound = map[protoreflect.FullName]bool{}
	t.Cleanup(func() { launches = saved })
	keyPair := withField("Widget", `name: "key_pair" number: 9 label: LABEL_OPTIONAL type: TYPE_STRING options { `+behaviors+` }`)
	template := withField("Widget", `name: "launch_template" number: 10 label: LABEL_OPTIONAL type: TYPE_STRING options { [google.api.field_behavior]: OUTPUT_ONLY }`,
		`name: "LaunchWidgetRequest"
		 field { name: "parent" number: 1 label: LABEL_OPTIONAL type: TYPE_STRING }
		 field { name: "launch_template" number: 2 label: LABEL_OPTIONAL type: TYPE_STRING }
		 field { name: "launch_template_data" number: 3 label: LABEL_OPTIONAL type: TYPE_STRING }`)
	return func(file *descriptorpb.FileDescriptorProto) {
		keyPair(file)
		template(file)
		withMethods(`name: "LaunchWidget" input_type: ".test.widgets.v1.LaunchWidgetRequest" output_type: ".google.longrunning.Operation"
			options { [google.longrunning.operation_info] { response_type: "Widget" metadata_type: "Widget" } }`)(file)
	}
}

// A launch's argument that the API requires is required only without a
// recipe. One the API makes optional is never required, keeps what the API
// answers, and says what leaving it out means, if the launch declares that.
func TestALaunchsArgumentMayBeRequiredOrOptional(t *testing.T) {
	const (
		required = `[google.api.field_behavior]: REQUIRED [google.api.field_behavior]: IMMUTABLE`
		optional = `[google.api.field_behavior]: OPTIONAL [google.api.field_behavior]: IMMUTABLE`
	)
	docs := map[protoreflect.Name]string{"key_pair": "without one, there is none"}
	for _, c := range []struct{ name, behaviors, want string }{
		{"required", required, `"key_pair": schema.StringAttribute{ MarkdownDescription: "Changing it replaces the widget. Required unless ` + "`launch_template`" + ` is set; left out, it is the template's.", Optional: true, Computed: true, Validators: []validator.String{framework.RequiredUnless{Template: "launch_template"}}, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), stringplanmodifier.RequiresReplaceIfConfigured()}, },`},
		{"optional", optional, `"key_pair": schema.StringAttribute{ MarkdownDescription: "Changing it replaces the widget. Left out, it is the template's when ` + "`launch_template`" + ` is set; without one, there is none. Removing it from the configuration keeps its current value.", Optional: true, Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), stringplanmodifier.RequiresReplaceIfConfigured()}, },`},
	} {
		t.Run(c.name, func(t *testing.T) {
			files, failure := run(t, withLaunch(t, c.behaviors, docs))
			if failure != "" {
				t.Fatal(failure)
			}
			contains(t, "widget.gen.go", files["internal/services/widgetsv1/widget.gen.go"], c.want)
		})
	}
	// An optional argument the declaration doesn't expect fails.
	if _, failure := run(t, withLaunch(t, optional, nil)); !strings.Contains(failure, "key_pair isn't required") {
		t.Errorf("generation failed with %q", failure)
	}
}

// A user input declared for a type the API doesn't have, or for a resource
// that isn't a launch, fails generation.
func TestUserInputsAreCheckedAgainstTheAPI(t *testing.T) {
	saved := userInputs
	t.Cleanup(func() { userInputs = saved })
	reset := func() { userInputsFound = map[protoreflect.FullName]bool{} }

	reset()
	userInputs = []userInput{{resource: "test.widgets.v1.Missing", field: "user_data", get: "GetX", set: "SetX"}}
	if _, failure := run(t, nil); !strings.Contains(failure, "user input: no resource type test.widgets.v1.Missing") {
		t.Errorf("a missing user input failed with %q", failure)
	}

	reset()
	userInputs = []userInput{{resource: "test.widgets.v1.Widget", field: "user_data", get: "GetX", set: "SetX"}}
	if _, failure := run(t, nil); !strings.Contains(failure, "user input: the Widget isn't a launch") {
		t.Errorf("a user input of a resource that isn't a launch failed with %q", failure)
	}
}

// withDeleteOption gives DeleteWidget a request with a boolean force, and
// declares it the delete option force_delete of widgets.
func withDeleteOption(t *testing.T, force string) func(*descriptorpb.FileDescriptorProto) {
	saved := deleteOptions
	deleteOptions = []deleteOption{{resource: "test.widgets.v1.Widget", attribute: "force_delete", field: "force", frees: true, doc: "Whether to force."}}
	t.Cleanup(func() { deleteOptions = saved })
	return func(file *descriptorpb.FileDescriptorProto) {
		request := new(descriptorpb.DescriptorProto)
		text := `name: "DeleteWidgetRequest" field { name: "name" number: 1 label: LABEL_OPTIONAL type: TYPE_STRING } ` + force
		if err := prototext.Unmarshal([]byte(text), request); err != nil {
			panic(err)
		}
		file.MessageType = append(file.MessageType, request)
		for _, m := range file.Service[0].Method {
			if m.GetName() == "DeleteWidget" {
				m.InputType = proto.String(".test.widgets.v1.DeleteWidgetRequest")
			}
		}
	}
}

// A delete option is an argument that only the delete uses: it is kept from
// the plan, and the delete sets the request's field from the state.
func TestADeleteOptionIsAnArgumentTheDeleteReadsFromTheState(t *testing.T) {
	files, failure := run(t, withDeleteOption(t, `field { name: "force" number: 2 label: LABEL_OPTIONAL type: TYPE_BOOL }`))
	if failure != "" {
		t.Fatal(failure)
	}
	code := files["internal/services/widgetsv1/widget.gen.go"]
	contains(t, "widget.gen.go", code,
		`"force_delete": schema.BoolAttribute{ MarkdownDescription: "Whether to force.", Optional: true, },`,
		"DeleteState: func(ctx context.Context, client *core.Client, m *widgetModel) error {",
		"&v1.DeleteWidgetRequest{Name: name, Force: m.ForceDelete.ValueBool()}",
		"FreesIDOnDelete: func(m *widgetModel) bool { return m.ForceDelete.ValueBool() },",
	)
	// Nothing answers with it, and nothing sends it but the delete.
	if n := strings.Count(code, "ForceDelete"); n != 3 {
		t.Errorf("the option is used %d times, not by the model, the delete and the id alone:\n%s", n, code)
	}
}

// An option whose request has no such boolean field fails generation.
func TestADeleteOptionNeedsABooleanFieldOfTheDeletesRequest(t *testing.T) {
	_, failure := run(t, withDeleteOption(t, `field { name: "force" number: 2 label: LABEL_OPTIONAL type: TYPE_STRING }`))
	if !strings.Contains(failure, "delete option force_delete: DeleteWidgetRequest has no boolean field force") {
		t.Errorf("generation failed with %q", failure)
	}
}

// withFreedID declares widgets a freed id.
func withFreedID(t *testing.T) {
	saved := freedIDs
	freedIDs = []freedID{{resource: "test.widgets.v1.Widget", why: "the test"}}
	t.Cleanup(func() { freedIDs = saved })
}

const widgetID = `name: "widget_id" number: 9 label: LABEL_OPTIONAL type: TYPE_STRING options { [google.api.field_behavior]: REQUIRED }`

// A resource whose delete frees its id may be replaced under the same id.
func TestAFreedIDLetsAReplacementKeepTheID(t *testing.T) {
	withFreedID(t)
	files, failure := run(t, withField("CreateWidgetRequest", widgetID))
	if failure != "" {
		t.Fatal(failure)
	}
	contains(t, "widget.gen.go", files["internal/services/widgetsv1/widget.gen.go"],
		`ClientID: func(m *widgetModel) types.String { return m.WidgetId },`,
		"FreesIDOnDelete: func(*widgetModel) bool { return true },",
	)
}

// A freed id needs an id the client chooses, and a delete option that frees
// it says so already.
func TestAFreedIDNeedsAClientIDAndNoFreeingOption(t *testing.T) {
	withFreedID(t)
	if _, failure := run(t, nil); !strings.Contains(failure, "freed id: the client doesn't choose Widget's id") {
		t.Errorf("a freed id without a client id failed with %q", failure)
	}
	option := withDeleteOption(t, `field { name: "force" number: 2 label: LABEL_OPTIONAL type: TYPE_BOOL }`)
	_, failure := run(t, func(file *descriptorpb.FileDescriptorProto) {
		withField("CreateWidgetRequest", widgetID)(file)
		option(file)
	})
	if !strings.Contains(failure, "freed id: Widget also has a delete option that frees its id") {
		t.Errorf("a freed id with a freeing delete option failed with %q", failure)
	}
}

// withRotation declares the rotation rotation_triggers of widgets, by the
// method RotateWidget, which answers with an operation on the widget, and
// the secret token it renews.
func withRotation(t *testing.T, method string) func(*descriptorpb.FileDescriptorProto) {
	savedRotations, savedSecrets := rotations, secrets
	rotations = []rotation{{resource: "test.widgets.v1.Widget", attribute: "rotation_triggers", method: "RotateWidget", renews: []protoreflect.Name{"token"}, doc: "Rotates the token."}}
	secrets = []secret{{"test.widgets.v1.Widget", "token"}}
	t.Cleanup(func() { rotations, secrets = savedRotations, savedSecrets })
	add := withField("Widget", `name: "token" number: 9 label: LABEL_OPTIONAL type: TYPE_STRING options { [google.api.field_behavior]: OUTPUT_ONLY }`)
	return func(file *descriptorpb.FileDescriptorProto) {
		add(file)
		withMethods(method)(file)
	}
}

const rotateWidget = `name: "RotateWidget" input_type: ".test.widgets.v1.NameRequest" output_type: ".google.longrunning.Operation"
	options { [google.longrunning.operation_info] { response_type: "Widget" metadata_type: "Widget" } }`

// A rotation is a map of strings that only the update reads: when it
// changes, the method is called and the attributes it renews are planned
// unknown. The API never answers with the map, and a data source has none.
func TestARotationIsAMapOfTriggersThatCallsTheMethodInPlace(t *testing.T) {
	files, failure := run(t, withRotation(t, rotateWidget))
	if failure != "" {
		t.Fatal(failure)
	}
	code := files["internal/services/widgetsv1/widget.gen.go"]
	contains(t, "widget.gen.go", code,
		`"rotation_triggers": schema.MapAttribute{ MarkdownDescription: "Rotates the token.", Optional: true, ElementType: types.StringType,`,
		"Rotation: &framework.Rotation[widgetModel, *v1.Widget]{",
		`Attribute: "rotation_triggers",`,
		"Triggers: func(m *widgetModel) *types.Map { return &m.RotationTriggers },",
		`Renews: []string{"token"},`,
		"Rotate: func(ctx context.Context, client *core.Client, name string) (*core.Operation[*v1.Widget], error) {",
		"RotateWidget(ctx, &v1.NameRequest{Name: name})",
	)
	// Nothing answers with it, and nothing sends it but the update.
	if n := strings.Count(code, "RotationTriggers"); n != 2 {
		t.Errorf("the triggers are used %d times, not by the model and the rotation alone:\n%s", n, code)
	}
	if strings.Contains(files["internal/services/widgetsv1/widget_data_source.gen.go"], "rotation_triggers") {
		t.Error("the data source has the triggers")
	}
}

// A rotation whose method doesn't answer with the resource, or isn't there,
// fails generation.
func TestARotationNeedsAMethodThatAnswersWithTheResource(t *testing.T) {
	_, failure := run(t, withRotation(t, `name: "RotateWidget" input_type: ".test.widgets.v1.NameRequest" output_type: ".google.longrunning.Operation"
		options { [google.longrunning.operation_info] { response_type: "Gadget" metadata_type: "Gadget" } }`))
	if !strings.Contains(failure, "rotation rotation_triggers: RotateWidget doesn't take a name and answer with the Widget") {
		t.Errorf("generation failed with %q", failure)
	}
	_, failure = run(t, withRotation(t, `name: "RotateOther" input_type: ".test.widgets.v1.NameRequest" output_type: ".google.longrunning.Operation"
		options { [google.longrunning.operation_info] { response_type: "Widget" metadata_type: "Widget" } }`))
	if !strings.Contains(failure, "rotation rotation_triggers: WidgetService has no method RotateWidget") {
		t.Errorf("generation failed with %q", failure)
	}
}

// withBytes gives Widget a launch recipe, an optional message holding the
// bytes field user_data with the given behaviours and comment.
func withBytes(behaviors, comment string) func(*descriptorpb.FileDescriptorProto) {
	add := withField("Widget", `name: "launch" number: 9 label: LABEL_OPTIONAL type: TYPE_MESSAGE type_name: ".test.widgets.v1.Launch" options { [google.api.field_behavior]: OPTIONAL }`,
		`name: "Launch"
		 field { name: "user_data" number: 1 label: LABEL_OPTIONAL type: TYPE_BYTES options { `+behaviors+` } }`)
	return func(file *descriptorpb.FileDescriptorProto) {
		add(file)
		if comment != "" {
			withComment("Launch", "user_data", comment)(file)
		}
	}
}

// An INPUT_ONLY bytes field is two sensitive strings, the text and its
// base64, that conflict, and are checked against the limit its comment
// states. One message sends them as one value, and the API never answers
// with it: the state keeps the plan's, and a data source has neither.
func TestABytesFieldIsTwoSensitiveStrings(t *testing.T) {
	files, failure := run(t, withBytes(`[google.api.field_behavior]: OPTIONAL [google.api.field_behavior]: INPUT_ONLY`,
		"Cloud-init data, at most 16 KiB (16384 bytes) once decoded."))
	if failure != "" {
		t.Fatal(failure)
	}
	code := files["internal/services/widgetsv1/widget.gen.go"]
	contains(t, "widget.gen.go", code,
		`"user_data": schema.StringAttribute{`,
		`"user_data_base64": schema.StringAttribute{`,
		`Sensitive: true, Validators: []validator.String{framework.BytesText(16384, "user_data_base64")},`,
		`Sensitive: true, Validators: []validator.String{framework.BytesBase64(16384, "user_data")},`,
		`UserData: framework.Bytes(framework.Attr(o, "user_data", types.StringNull()), framework.Attr(o, "user_data_base64", types.StringNull())),`,
		`"user_data": framework.Attr(prior, "user_data", types.StringNull()),`,
		`"user_data_base64": framework.Attr(prior, "user_data_base64", types.StringNull()),`,
	)
	if n := strings.Count(code, "UserData:"); n != 1 {
		t.Errorf("the field is set %d times, not once:\n%s", n, code)
	}
	if strings.Contains(files["internal/services/widgetsv1/widget_data_source.gen.go"], "user_data") {
		t.Errorf("the data source has the input-only bytes field")
	}
}

func TestBytesFieldsThatFailGeneration(t *testing.T) {
	const comment = "Data, at most 16384 bytes."
	for _, tc := range []struct {
		name   string
		change func(*descriptorpb.FileDescriptorProto)
		want   string
	}{
		{
			name:   "not input-only",
			change: withBytes(`[google.api.field_behavior]: OPTIONAL`, comment),
			want:   "Launch: field user_data: a bytes field is supported only when it is INPUT_ONLY and OPTIONAL",
		},
		{
			name:   "required",
			change: withBytes(`[google.api.field_behavior]: REQUIRED [google.api.field_behavior]: INPUT_ONLY`, comment),
			want:   "Launch: field user_data: a bytes field is supported only when it is INPUT_ONLY and OPTIONAL",
		},
		{
			name:   "output-only",
			change: withBytes(`[google.api.field_behavior]: OUTPUT_ONLY`, comment),
			want:   "Launch: field user_data: a bytes field is supported only when it is INPUT_ONLY and OPTIONAL",
		},
		{
			name:   "no limit",
			change: withBytes(`[google.api.field_behavior]: OPTIONAL [google.api.field_behavior]: INPUT_ONLY`, "Some data."),
			want:   "Launch: field user_data: the comment of a bytes field must state its size limit",
		},
		{
			name:   "at the top level",
			change: withField("Widget", `name: "blob" number: 9 label: LABEL_OPTIONAL type: TYPE_BYTES options { [google.api.field_behavior]: OPTIONAL [google.api.field_behavior]: INPUT_ONLY }`),
			want:   "field blob: a bytes field is supported only in a nested message",
		},
		{
			name:   "repeated",
			change: withField("Widget", `name: "blobs" number: 9 label: LABEL_REPEATED type: TYPE_BYTES options { [google.api.field_behavior]: OPTIONAL }`),
			want:   "field blobs: repeated bytes fields aren't supported yet",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, failure := run(t, tc.change)
			if !strings.Contains(failure, tc.want) {
				t.Errorf("generation failed with %q, want %q", failure, tc.want)
			}
		})
	}
}

// A type declared not exposed gets no resource or data source, so nothing
// calls its methods, which then have to be declared not managed; one the
// API doesn't have fails generation, and one of a package it hasn't yet
// waits.
func TestATypeNotExposedGetsNothing(t *testing.T) {
	for _, tc := range []struct {
		name     string
		resource protoreflect.FullName
		want     string // empty: generation succeeds
		ahead    bool
	}{
		{"no such type", "test.widgets.v1.Gizmo", "not exposed: no resource type test.widgets.v1.Gizmo", false},
		{"ahead of the API", "test.widgets.v1.Gizmo", "", true},
		{"a package the API hasn't yet", "test.gizmos.v1.Gizmo", "", false},
		{"declared", "test.widgets.v1.Widget", "test.widgets.v1.WidgetService.GetWidget: no resource or data source calls it, and it isn't declared not managed by Terraform", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			saved := typesNotExposed
			typesNotExposed = []notExposed{{tc.resource, "a test", tc.ahead}}
			t.Cleanup(func() { typesNotExposed = saved })
			_, failure := run(t, nil)
			if tc.want == "" && failure != "" || !strings.Contains(failure, tc.want) {
				t.Errorf("generation failed with %q, want %q", failure, tc.want)
			}
		})
	}
}

// A read-only singleton and the methods that read and set it, declared not
// exposed and not managed ahead of the API, pass generation both before the
// API has them and once it does, and get no resource or data source.
func TestASingletonDeclaredAheadPassesBeforeAndAfterTheAPIHasIt(t *testing.T) {
	field := `field { name: "limit" number: 2 label: LABEL_OPTIONAL type: TYPE_INT64 options { [google.api.field_behavior]: OUTPUT_ONLY } }`
	setSettings := `name: "SetSettings" input_type: ".test.widgets.v1.NameRequest" output_type: ".test.widgets.v1.Settings"`
	savedExposed, savedMethods := typesNotExposed, methodsNotManaged
	t.Cleanup(func() { typesNotExposed, methodsNotManaged = savedExposed, savedMethods })
	typesNotExposed = []notExposed{{"test.widgets.v1.Settings", "a test", true}}
	methodsNotManaged = []notManaged{
		{"test.widgets.v1.WidgetService.GetSettings", "a test", true},
		{"test.widgets.v1.WidgetService.SetSettings", "a test", true},
	}
	notExposedFound = map[protoreflect.FullName]bool{}
	if _, failure := run(t, nil); failure != "" {
		t.Errorf("before the API has them: %s", failure)
	}
	notExposedFound = map[protoreflect.FullName]bool{}
	files, failure := run(t, withSingleton(field, getSettings, setSettings))
	if failure != "" {
		t.Fatalf("once the API has them: %s", failure)
	}
	if strings.Contains(files["internal/services/widgetsv1/services.gen.go"], "settings") {
		t.Error("a type declared not exposed got a resource or data source")
	}
}
