package framework

import (
	"bytes"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestBytesPrefersTheTextAndDecodesTheBase64(t *testing.T) {
	null := types.StringNull()
	for _, tc := range []struct {
		name          string
		text, encoded types.String
		want          []byte
	}{
		{"text", types.StringValue("ä"), null, []byte("ä")},
		{"empty text", types.StringValue(""), null, []byte{}},
		{"base64", null, types.StringValue("H4sA/w=="), []byte{0x1f, 0x8b, 0x00, 0xff}},
		{"neither", null, null, nil},
		{"unknown", types.StringUnknown(), types.StringUnknown(), nil},
		{"invalid base64", null, types.StringValue("!"), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Bytes(tc.text, tc.encoded); !bytes.Equal(got, tc.want) {
				t.Errorf("Bytes = %v, want %v", got, tc.want)
			}
		})
	}
}
