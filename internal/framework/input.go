package framework

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"go.origincloud.eu/sdk/core"
	"google.golang.org/protobuf/proto"
)

// A BytesInput is a bytes field of a resource's recipe that no answer
// returns, such as an instance's user data, as two attributes (Bytes): it
// is sent when the resource is created, and a method of its own changes it
// in place while the resource is in the state the API allows that in; in
// any other state a change replaces the resource. A method of its own reads
// it too, which needs a permission of its own: it is read only when the
// resource is imported, the one time the state doesn't hold it.
type BytesInput[M any, P proto.Message] struct {
	// Singular names the input in messages, such as "user data".
	Singular string
	// Text and Base64 return the two attributes in a model.
	Text, Base64 func(*M) *types.String
	// Set changes the input of the resource named name, and answers with
	// an operation to wait on; Get reads it.
	Set func(ctx context.Context, client *core.Client, name string, data []byte) (*core.Operation[P], error)
	Get func(ctx context.Context, client *core.Client, name string) ([]byte, error)
}

// privateBoth reads the private state of a request and writes the
// response's.
type privateBoth struct {
	privateState
	privateWriter
}

// importedKey is the private state's key that marks a resource just
// imported: its bytes input isn't in the state, and is read once.
const importedKey = "imported"

// value returns the input's bytes in m.
func (b *BytesInput[M, P]) value(m *M) []byte {
	return Bytes(*b.Text(m), *b.Base64(m))
}

// changed says that the plan's input differs from the state's.
func (b *BytesInput[M, P]) changed(plan, state *M) bool {
	return !bytes.Equal(b.value(plan), b.value(state))
}

// set changes the input of the resource named name, as plan holds it, and
// waits until done.
func (b *BytesInput[M, P]) set(ctx context.Context, client *core.Client, name string, plan *M) (P, error) {
	var zero P
	op, err := b.Set(ctx, client, name, b.value(plan))
	if err != nil {
		return zero, err
	}
	return op.Wait(ctx)
}

// read sets the input of m from the API, for a resource just imported: the
// text when the bytes are UTF-8, and otherwise their base64. A caller
// without the permission to read it leaves the input unset, as does an
// instance without any.
func (b *BytesInput[M, P]) read(ctx context.Context, client *core.Client, name string, m *M) error {
	data, err := b.Get(ctx, client, name)
	var apiErr *core.Error
	if errors.As(err, &apiErr) && apiErr.Status == "PERMISSION_DENIED" {
		return nil
	}
	if err != nil {
		return err
	}
	text, encoded := b.Text(m), b.Base64(m)
	*text, *encoded = types.StringNull(), types.StringNull()
	switch {
	case len(data) == 0:
	case utf8.Valid(data):
		*text = types.StringValue(string(data))
	default:
		*encoded = types.StringValue(base64.StdEncoding.EncodeToString(data))
	}
	return nil
}

// markImported records in the private state that the resource was just
// imported.
func (r *Resource[M, P]) markImported(ctx context.Context, private privateWriter, diags *diag.Diagnostics) {
	if r.spec.Input != nil {
		diags.Append(private.SetKey(ctx, importedKey, []byte("true"))...)
	}
}

// readImported reads the bytes input into m when the resource was just
// imported, and clears the mark.
func (r *Resource[M, P]) readImported(ctx context.Context, name string, m *M, private privateBoth, diags *diag.Diagnostics) {
	if r.spec.Input == nil {
		return
	}
	marked, d := private.GetKey(ctx, importedKey)
	if diags.Append(d...); diags.HasError() || len(marked) == 0 {
		return
	}
	if err := r.spec.Input.read(ctx, r.client, name, m); err != nil {
		diags.AddError(r.summary("read the "+r.spec.Input.Singular+" of"), err.Error())
		return
	}
	diags.Append(private.SetKey(ctx, importedKey, nil)...)
}

// BytesReplaceUnlessIn is the plan modifier of the two attributes of a
// bytes input, text and base64: a change of the bytes they send replaces
// the resource, unless the attribute stateAttribute, a string of the
// state, is one of inPlace, the states in which a method of its own changes
// it. The same bytes, however written, change nothing.
func BytesReplaceUnlessIn(text, base64, stateAttribute string, inPlace ...string) planmodifier.String {
	return bytesReplace{text: text, base64: base64, state: stateAttribute, inPlace: inPlace}
}

type bytesReplace struct {
	text, base64, state string
	inPlace             []string
}

func (m bytesReplace) Description(context.Context) string {
	return fmt.Sprintf("Changing it replaces the resource, unless its `%s` is one of %v, when it is changed in place.", m.state, m.inPlace)
}

func (m bytesReplace) MarkdownDescription(ctx context.Context) string { return m.Description(ctx) }

func (m bytesReplace) PlanModifyString(ctx context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	// A create or a destroy.
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	parent := req.Path.ParentPath()
	var planned, kept [2]types.String
	for i, name := range []string{m.text, m.base64} {
		if resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, parent.AtName(name), &planned[i])...); resp.Diagnostics.HasError() {
			return
		}
		if resp.Diagnostics.Append(req.State.GetAttribute(ctx, parent.AtName(name), &kept[i])...); resp.Diagnostics.HasError() {
			return
		}
	}
	// Unknown, it may change: it is a change until it is known.
	if !planned[0].IsUnknown() && !planned[1].IsUnknown() && bytes.Equal(Bytes(planned[0], planned[1]), Bytes(kept[0], kept[1])) {
		return
	}
	var state types.String
	if resp.Diagnostics.Append(req.State.GetAttribute(ctx, parent.AtName(m.state), &state)...); resp.Diagnostics.HasError() {
		return
	}
	if !state.IsNull() && !state.IsUnknown() && slices.Contains(m.inPlace, state.ValueString()) {
		return
	}
	resp.RequiresReplace = true
}
