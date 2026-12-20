package main

import (
	"fmt"
	"slices"
	"strings"

	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// A resource type with several parents, such as a role binding, which is an
// organization's or a project's, is one the service creates under more
// than one of its patterns. Its resource and list data source take an
// attribute for each parent's id, `organization` and `project`, of which
// the configuration sets one.
//
// A resource that is a child of such a type, such as a service account's
// key, has its parent's places too: its attributes `organization` and
// `project`, of which the one its parent is in is set, and a parent
// attribute that takes a full name of any of the parent's patterns.
//
// The API marks it, by the create's HTTP bindings, but the provider offers
// the parents of the types declared here alone: every other is created
// under the parent of its create's first binding (choosePattern). A
// declaration the API doesn't have fails generation, as a rename does.
type multiParent struct {
	// resource is the message, such as origincloud.iam.v1beta1.RoleBinding.
	resource protoreflect.FullName
	// relation is the word between the resource and its parent in the
	// parent attributes' descriptions, such as a binding is "on" a project.
	relation string
	// movedToParent are the parent attributes that an earlier release's
	// state held as a field beside the first parent, such as a binding's
	// project: its state is upgraded to a name under that parent.
	movedToParent []string
}

var multiParents = []multiParent{{
	resource: "origincloud.iam.v1beta1.RoleBinding",
	relation: "on",
	// v0.59.0 and before: a binding was the organization's, and held the
	// full name of the project it was limited to.
	movedToParent: []string{"project"},
}, {
	resource: "origincloud.iam.v1beta1.ServiceAccount",
	relation: "in",
}}

// multiParentsFound are the declared types whose resource was generated.
var multiParentsFound = map[protoreflect.FullName]bool{}

// severalPatterns are the patterns of the declared types, by short code and
// by each of their patterns: what tells that a child's parent has several.
var severalPatterns map[string]map[string][]string

// declaredParents returns the declaration of the resource type message.
func declaredParents(message protoreflect.FullName) (multiParent, bool) {
	i := slices.IndexFunc(multiParents, func(m multiParent) bool { return m.resource == message })
	if i < 0 {
		return multiParent{}, false
	}
	return multiParents[i], true
}

// collectParents records t's patterns when it is declared to have several
// parents.
func collectParents(t resourceType) {
	if _, ok := declaredParents(t.message.Desc.FullName()); !ok {
		return
	}
	if severalPatterns[t.shortcode] == nil {
		severalPatterns[t.shortcode] = map[string][]string{}
	}
	for _, p := range t.patterns {
		severalPatterns[t.shortcode][p] = t.patterns
	}
}

// A place is one of the parents of a resource type with several.
type place struct {
	// variable is the parent's, such as project, and collection the one it
	// is named in, such as projects.
	variable, collection string
	// pattern is the resource's under this parent.
	pattern string
}

// applyParents sets the parents of a resource type declared to have
// several. Each pattern is `{collection}/{variable}/` followed by the
// same segments, and the create has an HTTP binding of each parent.
func applyParents(t *resourceType) error {
	declared, ok := declaredParents(t.message.Desc.FullName())
	if !ok {
		return applyParentsOfParent(t)
	}
	multiParentsFound[declared.resource] = true
	if t.create == nil || t.singleton() || t.idField() != nil || t.addition != nil {
		return fmt.Errorf("several parents: only a resource created by its Create, under an id the API chooses, is supported")
	}
	if len(t.patterns) < 2 {
		return fmt.Errorf("several parents: the resource has one pattern, %v", t.patterns)
	}
	rule, _ := proto.GetExtension(t.create.Desc.Options(), annotations.E_Http).(*annotations.HttpRule)
	bound := map[string]bool{}
	for _, r := range append([]*annotations.HttpRule{rule}, rule.GetAdditionalBindings()...) {
		if binding := parentBinding.FindStringSubmatch(r.GetPost()); binding != nil {
			bound[binding[1]] = true
		}
	}
	var places []place
	own := ""
	for _, pattern := range t.patterns {
		segments := strings.Split(pattern, "/")
		if len(segments) != 4 || patternVariable.MatchString(segments[0]) || !patternVariable.MatchString(segments[1]) {
			return fmt.Errorf("several parents: the pattern %s isn't one of a parent of one variable, {collection}/{id}/...", pattern)
		}
		rest := strings.Join(segments[2:], "/")
		if own == "" {
			own = rest
		}
		variable := patternVariables(segments[1])[0]
		if rest != own || slices.ContainsFunc(places, func(p place) bool { return p.variable == variable }) {
			return fmt.Errorf("several parents: the patterns %v aren't the same resource under different parents", t.patterns)
		}
		if !bound[segments[0]+"/*"] {
			return fmt.Errorf("several parents: Create%s has no HTTP binding of the parent %s/*", t.message.Desc.Name(), segments[0])
		}
		places = append(places, place{variable: variable, collection: segments[0], pattern: pattern})
	}
	for _, v := range declared.movedToParent {
		if !slices.ContainsFunc(places[1:], func(p place) bool { return p.variable == v }) {
			return fmt.Errorf("several parents: %s isn't a parent beside the first, which a field moved to", v)
		}
	}
	t.places, t.movedToParent, t.relation = places, declared.movedToParent, declared.relation
	// The first parent's is the one the other rules read.
	t.pattern, t.variables = places[0].pattern, patternVariables(places[0].pattern)
	return nil
}

// applyParentsOfParent sets the places of a child of a resource type with
// several parents: one for each of the parent's patterns, which the child
// has a pattern under.
func applyParentsOfParent(t *resourceType) error {
	pattern, ok := t.parentResource()
	if !ok {
		return nil
	}
	parents := severalPatterns[t.shortcode][pattern]
	if parents == nil {
		return nil
	}
	var places []place
	var patterns []string
	own := ""
	for _, parent := range parents {
		i := slices.IndexFunc(t.patterns, func(p string) bool {
			rest, ok := strings.CutPrefix(p, parent+"/")
			return ok && strings.Count(rest, "/") == 1 && (own == "" || rest == own)
		})
		if i < 0 {
			return fmt.Errorf("several parents: the patterns %v have none under the parent's %s", t.patterns, parent)
		}
		own = strings.TrimPrefix(t.patterns[i], parent+"/")
		segments := strings.Split(parent, "/")
		places = append(places, place{variable: patternVariables(segments[1])[0], collection: segments[0], pattern: t.patterns[i]})
		patterns = append(patterns, t.patterns[i])
	}
	if len(patterns) != len(t.patterns) {
		return fmt.Errorf("several parents: the patterns %v aren't those of the parent's %v", t.patterns, parents)
	}
	t.places, t.patterns, t.parentPatterns = places, patterns, parents
	t.pattern, t.variables = patterns[0], patternVariables(patterns[0])
	return nil
}

// childOfSeveralParents says that the type's places are those of the
// resource it is a child of.
func (t resourceType) childOfSeveralParents() bool { return t.parentPatterns != nil }

// patternsText are the patterns of a resource's full name, for its
// description.
func (t resourceType) patternsText() string {
	patterns := []string{t.pattern}
	if t.places != nil {
		patterns = t.patterns
	}
	var full []string
	for _, p := range patterns {
		full = append(full, fmt.Sprintf("`//%s.%s/%s`", t.shortcode, apiDomain, p))
	}
	return strings.Join(full, " or ")
}

// placeNames are the parents' attributes, in the order of the patterns.
func (t resourceType) placeNames() []string {
	var names []string
	for _, p := range t.places {
		names = append(names, p.variable)
	}
	return names
}

// placeAttributes returns the attributes of a resource's parents, one of
// which is set, without their descriptions.
func placeAttributes(t resourceType) []attribute {
	var attrs []attribute
	for i, p := range t.places {
		a := attribute{
			name: p.variable, goName: camel(p.variable), kind: "String", optional: true, place: true, nameValue: i,
			validators: []func(c conv) string{func(c conv) string { return c.framework("BareID") + "()" }},
		}
		attrs = append(attrs, a)
	}
	return attrs
}

// resourceParentAttributes are the parents' attributes of a resource.
func resourceParentAttributes(t resourceType) []attribute {
	attrs := placeAttributes(t)
	names := t.placeNames()
	singular := words(t.singular)
	for i := range attrs {
		attrs[i].replace = true
		subject, relation := singular, t.relation
		if t.childOfSeveralParents() {
			subject, relation = t.parentWords(), "in"
		}
		attrs[i].doc = fmt.Sprintf("The id of the %s the %s is %s. Set exactly one of %s. Changing it replaces the %s.", words(attrs[i].name), subject, relation, codeList(names), singular)
	}
	attrs[0].validators = append(attrs[0].validators, func(c conv) string { return c.framework("ExactlyOne") + "(" + quoted(names) + ")" })
	return attrs
}

// parentWords names the resource a child is a child of, such as "service
// account".
func (t resourceType) parentWords() string {
	return words(t.variables[len(t.variables)-2])
}

// listFilter returns the list request's field that limits the first
// parent's list to another parent, such as a binding list's project; nil
// when it has none.
func (t resourceType) listFilter(variable string) *protogen.Field {
	if t.places == nil || t.childOfSeveralParents() || t.list == nil || variable == t.places[0].variable {
		return nil
	}
	f := fieldNamed(t.list.Input, variable)
	if f == nil || f.Desc.Kind() != protoreflect.StringKind || f.Desc.IsList() {
		return nil
	}
	return f
}

// filterService is the short code of the service whose resource a list's
// filter names, as its resource reference says.
func filterService(f *protogen.Field) (string, error) {
	reference, _ := proto.GetExtension(f.Desc.Options(), annotations.E_ResourceReference).(*annotations.ResourceReference)
	service, _, ok := strings.Cut(reference.GetType(), "."+apiDomain+"/")
	if !ok {
		return "", fmt.Errorf("the list's filter %s has no resource reference to a type of the platform", f.Desc.Name())
	}
	return service, nil
}

// listParentAttributes are the parents' attributes of a list data source.
// When the first parent's list can be limited to each other parent, the
// first may be set beside one of them; otherwise exactly one is set.
func listParentAttributes(t resourceType) []attribute {
	attrs := placeAttributes(t)
	names := t.placeNames()
	first := names[0]
	plural := words(t.plural)
	combined := !slices.ContainsFunc(names[1:], func(v string) bool { return t.listFilter(v) == nil })
	rule, check := "Set exactly one of "+codeList(names)+".", "ExactlyOne"
	if combined {
		rule, check = "Set at least one of "+codeList(names)+".", "AtLeastOne"
	}
	for i := range attrs {
		w := words(attrs[i].name)
		attrs[i].doc = fmt.Sprintf("The id of the %s whose %s to list. %s", w, plural, rule)
		if t.childOfSeveralParents() {
			attrs[i].doc = fmt.Sprintf("The id of the %s the %s is in. %s", w, t.parentWords(), rule)
		}
		if i > 0 && combined {
			attrs[i].doc = fmt.Sprintf("The id of the %s whose %s to list. Alone, lists the %[1]s's own; with `%[3]s`, the %[3]s's list limited to this %[1]s. %[4]s", w, plural, first, rule)
		}
	}
	attrs[0].validators = append(attrs[0].validators, func(c conv) string { return c.framework(check) + "(" + quoted(names) + ")" })
	return attrs
}

// codeList writes names as code, the last two joined by "and".
func codeList(names []string) string {
	code := make([]string, len(names))
	for i, n := range names {
		code[i] = "`" + n + "`"
	}
	return strings.Join(code[:len(code)-1], ", ") + " and " + code[len(code)-1]
}

// placeExpression returns the Go expression building a resource's parent
// from the one of a model's parent attributes that is set.
func placeExpression(c conv, t resourceType, model string) string {
	var places []string
	for _, p := range t.places {
		places = append(places, fmt.Sprintf("%s{Collection: %q, ID: %s.%s}", c.framework("Place"), p.collection, model, camel(p.variable)))
	}
	return c.framework("PlaceName") + "(" + strings.Join(places, ", ") + ")"
}

// checkMultiParentsFound fails on a declared type the API doesn't have, or
// no longer has, in one of the API's packages, those of files.
func checkMultiParentsFound(files []*protogen.File) error {
	for _, m := range multiParents {
		published := slices.ContainsFunc(files, func(f *protogen.File) bool {
			return strings.HasPrefix(string(m.resource), string(f.Desc.Package())+".")
		})
		if published && !multiParentsFound[m.resource] {
			return fmt.Errorf("several parents: no resource type %s", m.resource)
		}
	}
	return nil
}
