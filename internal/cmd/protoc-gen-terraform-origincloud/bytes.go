package main

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/protobuf/compiler/protogen"
)

// A bytes field is two string attributes, `name`, set as its UTF-8 bytes,
// and `name_base64`, its base64 encoding for data that isn't text. They
// conflict with each other, and both are sensitive. Only an INPUT_ONLY,
// OPTIONAL field of a nested message is supported: the API never answers
// with it, so the state keeps what the plan set, and a data source leaves
// it out. The decoded size is checked at plan time against the limit the
// field's comment states, "at most 16384 bytes".

// bytesLimit finds the size limit a bytes field's comment states: "at most
// 16 KiB (16384 bytes)", "at most 16384 bytes".
var bytesLimit = regexp.MustCompile(`at most [^.;]*?(\d+) bytes`)

// bytesAttributes returns the attributes of the bytes field f, none for a
// data source's.
func bytesAttributes(s scope, f *protogen.Field) ([]attribute, error) {
	behaviors := fieldBehaviors(f)
	if len(behaviors) != 2 || !slices.Contains(behaviors, annotations.FieldBehavior_INPUT_ONLY) || !slices.Contains(behaviors, annotations.FieldBehavior_OPTIONAL) {
		return nil, fmt.Errorf("a bytes field is supported only when it is INPUT_ONLY and OPTIONAL, and nothing else, as the API never answers with it; its field behaviors are %v", behaviors)
	}
	if f.Oneof != nil || f.Desc.HasOptionalKeyword() {
		return nil, fmt.Errorf("a bytes field can't be in a oneof or have explicit presence (proto3 optional)")
	}
	if s.computed {
		return nil, nil
	}
	if !s.nested || s.inElements {
		return nil, fmt.Errorf("a bytes field is supported only in a nested message that isn't a repeated or map field's element")
	}
	comment := prose(f.Comments.Leading)
	m := bytesLimit.FindStringSubmatch(comment)
	if m == nil {
		return nil, fmt.Errorf("the comment of a bytes field must state its size limit, such as \"at most 16384 bytes\"")
	}
	limit, err := strconv.Atoi(m[1])
	if err != nil || limit <= 0 {
		return nil, fmt.Errorf("the size limit %q of a bytes field isn't a positive number", m[1])
	}

	name := string(f.Desc.Name())
	other := name + "_base64"
	text := attribute{name: name, goName: f.GoName, field: f, kind: "String", sensitive: true, bytes: "text"}
	text.doc = strings.TrimSpace(comment + fmt.Sprintf(" Set as text, sent as its UTF-8 bytes; `%s` sets it as base64 instead, and only one of them may be set. At most %d bytes once decoded. Sensitive: it doesn't show in plan output.", other, limit))
	encoded := attribute{name: other, goName: f.GoName + "Base64", field: f, kind: "String", sensitive: true, bytes: "base64"}
	encoded.doc = strings.TrimSpace(comment + fmt.Sprintf(" Set as base64 (the standard alphabet, padded), for data that isn't text, such as gzip; `%s` sets it as text instead, and only one of them may be set. At most %d bytes once decoded. Sensitive: it doesn't show in plan output.", name, limit))
	text.validators = []func(c conv) string{func(c conv) string {
		return c.framework("BytesText") + "(" + strconv.Itoa(limit) + ", " + fmt.Sprintf("%q", other) + ")"
	}}
	encoded.validators = []func(c conv) string{func(c conv) string {
		return c.framework("BytesBase64") + "(" + strconv.Itoa(limit) + ", " + fmt.Sprintf("%q", name) + ")"
	}}
	for _, a := range []*attribute{&text, &encoded} {
		if err := applyBehaviors(s, a, behaviors); err != nil {
			return nil, err
		}
	}
	return []attribute{text, encoded}, nil
}
