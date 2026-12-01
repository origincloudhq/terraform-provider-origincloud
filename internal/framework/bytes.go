package framework

import (
	"context"
	"encoding/base64"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// A bytes field is two string attributes, `name` (the field's UTF-8 bytes)
// and `name_base64` (its base64 encoding, for data that isn't text). At most
// one is set. The validators never put a value in a diagnostic: the field is
// sensitive.

// Bytes returns the bytes field's value from its two attributes: the text's
// UTF-8 bytes, or the base64 attribute's decoding. nil when neither is set,
// and for a base64 attribute that isn't valid, which BytesBase64 refuses at
// plan time.
func Bytes(text, encoded types.String) []byte {
	switch {
	case !text.IsNull() && !text.IsUnknown():
		return []byte(text.ValueString())
	case !encoded.IsNull() && !encoded.IsUnknown():
		b, err := base64.StdEncoding.DecodeString(encoded.ValueString())
		if err != nil {
			return nil
		}
		return b
	}
	return nil
}

// BytesText validates the text attribute of a bytes field: at most limit
// bytes, and not set together with other, the base64 attribute next to it.
func BytesText(limit int, other string) validator.String {
	return bytesValidator{limit: limit, other: other}
}

// BytesBase64 validates the base64 attribute of a bytes field: valid base64
// that decodes to at most limit bytes, and not set together with other, the
// text attribute next to it.
func BytesBase64(limit int, other string) validator.String {
	return bytesValidator{limit: limit, other: other, encoded: true}
}

type bytesValidator struct {
	limit   int
	other   string
	encoded bool
}

func (v bytesValidator) Description(context.Context) string {
	if v.encoded {
		return fmt.Sprintf("must be valid base64 of at most %d bytes once decoded, and not set together with %s", v.limit, v.other)
	}
	return fmt.Sprintf("must be at most %d bytes, and not set together with %s", v.limit, v.other)
}

func (v bytesValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v bytesValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() {
		return
	}
	// Both are checked, so that the one that conflicts is named whichever
	// of them Terraform validates first.
	var other types.String
	if resp.Diagnostics.Append(req.Config.GetAttribute(ctx, req.Path.ParentPath().AtName(v.other), &other)...); resp.Diagnostics.HasError() {
		return
	}
	if !other.IsNull() && !other.IsUnknown() {
		resp.Diagnostics.AddAttributeError(req.Path, "Conflicting configuration arguments",
			fmt.Sprintf("%s cannot be set together with %s.", lastName(req.Path), v.other))
	}
	if req.ConfigValue.IsUnknown() {
		return
	}
	size := len(req.ConfigValue.ValueString())
	if v.encoded {
		b, err := base64.StdEncoding.DecodeString(req.ConfigValue.ValueString())
		if err != nil {
			resp.Diagnostics.AddAttributeError(req.Path, "Invalid base64", "The value isn't valid base64 (the standard alphabet, padded).")
			return
		}
		size = len(b)
	}
	if size > v.limit {
		resp.Diagnostics.AddAttributeError(req.Path, "Too large", fmt.Sprintf("The value is %d bytes, at most %d are allowed.", size, v.limit))
	}
}

// lastName returns the name of p's last step.
func lastName(p path.Path) string {
	steps := p.Steps()
	if len(steps) == 0 {
		return p.String()
	}
	if name, ok := steps[len(steps)-1].(path.PathStepAttributeName); ok {
		return string(name)
	}
	return p.String()
}
