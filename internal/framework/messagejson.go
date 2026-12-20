package framework

import (
	"bytes"
	"encoding/json"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// A field closing a cycle of messages, such as a type's element type, has no
// Terraform schema. It is output only, so it is a string of its JSON, as
// protojson writes it but with the proto field names, which are the
// attributes' names, compact and with sorted keys. Unset fields and default
// values are left out. Equal messages give the same string, so no prior
// value is needed to keep it from one read to the next.

// MessageJSON returns a message field as a string attribute; null when it
// is unset.
func MessageJSON[P interface {
	proto.Message
	comparable
}](p P) types.String {
	var nilP P
	if p == nilP {
		return types.StringNull()
	}
	encoded, err := messageJSON(p)
	if err != nil {
		return types.StringNull() // an invalid message from the API
	}
	return types.StringValue(string(encoded))
}

// MessageListJSON returns a repeated message field as a string attribute of
// one JSON array: [] when it is empty.
func MessageListJSON[P proto.Message](items []P) types.String {
	return messagesJSON(items, false)
}

// MessageSetJSON is MessageListJSON for a repeated field whose order the
// API doesn't keep: its elements are sorted by their JSON.
func MessageSetJSON[P proto.Message](items []P) types.String {
	return messagesJSON(items, true)
}

// MessageMapJSON returns a map field of messages as a string attribute of
// one JSON object: {} when it is empty.
func MessageMapJSON[P proto.Message](items map[string]P) types.String {
	elements := make(map[string]json.RawMessage, len(items))
	for k, item := range items {
		encoded, err := messageJSON(item)
		if err != nil {
			return types.StringNull()
		}
		elements[k] = encoded
	}
	return jsonOf(elements)
}

func messagesJSON[P proto.Message](items []P, unordered bool) types.String {
	elements := make([]json.RawMessage, len(items))
	for i, item := range items {
		encoded, err := messageJSON(item)
		if err != nil {
			return types.StringNull()
		}
		elements[i] = encoded
	}
	if unordered {
		slices.SortFunc(elements, func(a, b json.RawMessage) int { return bytes.Compare(a, b) })
	}
	return jsonOf(elements)
}

func jsonOf(v any) types.String {
	encoded, err := json.Marshal(v)
	if err != nil {
		return types.StringNull()
	}
	return types.StringValue(string(encoded))
}

// messageJSON writes m with encoding/json, which sorts the keys, as
// protojson varies its spacing on purpose.
func messageJSON(m proto.Message) (json.RawMessage, error) {
	encoded, err := protojson.MarshalOptions{UseProtoNames: true}.Marshal(m)
	if err != nil {
		return nil, err
	}
	var value any
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber() // each number as protojson wrote it
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	return json.Marshal(value)
}
