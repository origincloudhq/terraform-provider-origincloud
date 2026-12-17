package framework

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// A resource with several parents, such as a role binding, which is an
// organization's or a project's, has an attribute for each parent's id, of
// which one is set: its names are one pattern per parent,
// `{collection}/{id}/...`.

// A Place is one of the parents a resource may have: the collection the
// parent is named in, such as projects, and the attribute holding its id.
type Place struct {
	Collection string
	ID         types.String
}

// PlaceName returns the relative name of the first of places that is set,
// such as projects/my-project, which the requests that create or list the
// resource take as their parent. The schema's validators see to it that
// one is set.
func PlaceName(places ...Place) string {
	for _, p := range places {
		if !p.ID.IsNull() {
			return p.Collection + "/" + p.ID.ValueString()
		}
	}
	return ""
}

// PlaceFilter returns the full name of the resource of service that a list
// under the parent broader is limited to, `//{service}.../{collection}/{id}`;
// none when id is left out, or broader is, in which case id names the
// list's parent itself.
func PlaceFilter(broader types.String, service, collection string, id types.String) string {
	if broader.IsNull() || id.IsNull() {
		return ""
	}
	name, err := fullName(service, collection+"/"+id.ValueString())
	if err != nil {
		// Sent as it is, the API says what is wrong with it.
		return collection + "/" + id.ValueString()
	}
	return name
}

// PlaceValues returns the parent attributes' values for name, one per
// pattern, in order: the parent's id for the pattern name has, and null
// for the others.
func PlaceValues(name string, patterns ...string) ([]types.String, error) {
	values := make([]types.String, len(patterns))
	found := false
	for i, pattern := range patterns {
		values[i] = types.StringNull()
		if v, err := NameValues(pattern, name); err == nil && !found {
			values[i], found = types.StringValue(v[0]), true
		}
	}
	if !found {
		return nil, notOfPatterns(name, patterns)
	}
	return values, nil
}

// notOfPatterns says that name has none of patterns.
func notOfPatterns(name string, patterns []string) error {
	return fmt.Errorf("%q isn't a name of the form %s", name, strings.Join(patterns, " or "))
}

// UpgradeRawParentField upgrades the JSON of a state that held variable,
// one of a resource's parents now, as a field beside its first parent: a
// binding's project, the project's full or relative name, under a name in
// the organization. The resource's name becomes the one under that parent,
// with the id it had, variable the parent's id, and the other parents
// null. A field left empty, which named no such parent, becomes null. A
// state without the field is left as it is.
func UpgradeRawParentField(service string, patterns []string, variable string, raw []byte) ([]byte, error) {
	var state map[string]json.RawMessage
	if err := json.Unmarshal(raw, &state); err != nil {
		return nil, fmt.Errorf("the state isn't a JSON object: %w", err)
	}
	var held *string
	if err := json.Unmarshal(state[variable], &held); err != nil || held == nil {
		return raw, nil
	}
	set := func(attribute string, value any) error {
		encoded, err := json.Marshal(value)
		state[attribute] = encoded
		return err
	}
	if *held == "" {
		if err := set(variable, nil); err != nil {
			return nil, err
		}
		return json.Marshal(state)
	}
	var name string
	if err := json.Unmarshal(state["name"], &name); err != nil {
		return nil, fmt.Errorf("the state has %s %q and no name", variable, *held)
	}
	i := slices.IndexFunc(patterns, func(p string) bool { return slices.Contains(patternVariables(p), variable) })
	segments := strings.Split(RelativeResourceName(service, name), "/")
	if i < 0 || len(segments) < 2 {
		return nil, fmt.Errorf("the state's name %q can't be moved under its %s", name, variable)
	}
	id := (*held)[strings.LastIndex(*held, "/")+1:]
	pattern := strings.Split(patterns[i], "/")
	moved := strings.Join(append([]string{pattern[0], id}, segments[len(segments)-2:]...), "/")
	full, err := fullName(service, moved)
	if err != nil {
		return nil, err
	}
	for _, p := range patterns {
		if err := set(patternVariables(p)[0], nil); err != nil {
			return nil, err
		}
	}
	for attribute, value := range map[string]string{variable: id, "name": moved, "id": full} {
		if err := set(attribute, value); err != nil {
			return nil, err
		}
	}
	return json.Marshal(state)
}

// BareID validates that a parent's attribute holds its id, such as a
// project's `my-project`, not its name.
func BareID() validator.String { return bareIDValidator{} }

type bareIDValidator struct{}

func (bareIDValidator) Description(context.Context) string {
	return "value must be an id, without a /, not a resource name"
}

func (v bareIDValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v bareIDValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if s := req.ConfigValue.ValueString(); s == "" || strings.Contains(s, "/") {
		resp.Diagnostics.AddAttributeError(req.Path, "Not an id", fmt.Sprintf("%s, got %q", v.Description(ctx), s))
	}
}

// AtLeastOne validates that at least one of the named top-level attributes
// of the configuration is set, which the attribute it is on is one of: a
// value not known yet counts as set.
func AtLeastOne(names ...string) validator.String { return atLeastOneValidator{names} }

type atLeastOneValidator struct{ names []string }

func (v atLeastOneValidator) Description(context.Context) string {
	return "at least one of " + strings.Join(v.names, ", ") + " must be set"
}

func (v atLeastOneValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v atLeastOneValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	for _, name := range v.names {
		var value attr.Value
		if resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(name), &value)...); resp.Diagnostics.HasError() {
			return
		}
		if !value.IsNull() {
			return
		}
	}
	resp.Diagnostics.AddAttributeError(req.Path, "At least one is required", fmt.Sprintf("Set %s.", strings.Join(v.names, " or ")))
}
