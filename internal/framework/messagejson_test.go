package framework

import (
	"testing"

	"google.golang.org/protobuf/types/descriptorpb"
)

func TestAMessageIsAStringOfItsJSON(t *testing.T) {
	// A message that holds itself, with a nested one, an enum and a number.
	field := func(name string) *descriptorpb.FieldDescriptorProto {
		return &descriptorpb.FieldDescriptorProto{Name: &name, TypeName: new(string), Type: descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum()}
	}
	number := int32(7)
	b, a := field("b"), field("a")
	b.Number = &number
	m := &descriptorpb.DescriptorProto{Field: []*descriptorpb.FieldDescriptorProto{b}}
	// Compact, with sorted keys and the proto field names; unset is left out.
	const bJSON = `{"name":"b","number":7,"type":"TYPE_MESSAGE","type_name":""}`
	if got := MessageJSON(m); got.ValueString() != `{"field":[`+bJSON+`]}` {
		t.Errorf("MessageJSON = %v", got)
	}
	if got := MessageJSON((*descriptorpb.DescriptorProto)(nil)); !got.IsNull() {
		t.Errorf("MessageJSON(nil) = %v", got)
	}
	const aJSON = `{"name":"a","type":"TYPE_MESSAGE","type_name":""}`
	fields := []*descriptorpb.FieldDescriptorProto{b, a}
	if got := MessageListJSON(fields); got.ValueString() != "["+bJSON+","+aJSON+"]" {
		t.Errorf("MessageListJSON = %v", got)
	}
	// A set's elements are in one order, whatever the API's.
	if got := MessageSetJSON(fields); got.ValueString() != "["+aJSON+","+bJSON+"]" {
		t.Errorf("MessageSetJSON = %v", got)
	}
	if got := MessageMapJSON(map[string]*descriptorpb.FieldDescriptorProto{"y": a, "x": a}); got.ValueString() != `{"x":`+aJSON+`,"y":`+aJSON+`}` {
		t.Errorf("MessageMapJSON = %v", got)
	}
	if list, byKey := MessageListJSON(fields[:0]), MessageMapJSON[*descriptorpb.FieldDescriptorProto](nil); list.ValueString() != "[]" || byKey.ValueString() != "{}" {
		t.Errorf("empty = %v, %v", list, byKey)
	}
}
