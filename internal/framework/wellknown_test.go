package framework

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"google.golang.org/genproto/googleapis/type/date"
	"google.golang.org/protobuf/types/known/structpb"
)

func TestADateIsAStringInItsISOForm(t *testing.T) {
	if got := Date(&date.Date{Year: 2026, Month: 11, Day: 1}, types.StringNull()); got.ValueString() != "2026-11-01" {
		t.Errorf("Date = %v", got)
	}
	// A date without a year, month or day, or none, is null.
	for _, d := range []*date.Date{nil, {Month: 11, Day: 1}, {Year: 2026}} {
		if got := Date(d, types.StringNull()); !got.IsNull() {
			t.Errorf("Date(%v) = %v, want null", d, got)
		}
	}
	d := DateToProto(types.StringValue("2026-11-01"))
	if d.GetYear() != 2026 || d.GetMonth() != 11 || d.GetDay() != 1 {
		t.Errorf("DateToProto = %v", d)
	}
	for _, v := range []types.String{types.StringNull(), types.StringUnknown(), types.StringValue("2026-13-01"), types.StringValue("1 Nov 2026")} {
		if DateToProto(v) != nil {
			t.Errorf("DateToProto(%v) isn't nil", v)
		}
	}
}

func TestAJSONFieldIsAStringOfItsJSON(t *testing.T) {
	// Compact, with sorted keys, whatever the configuration wrote.
	object := StructToProto(types.StringValue(`{ "b": [1.5, true, null], "a": "x" }`))
	if got := Struct(object, types.StringNull()); got.ValueString() != `{"a":"x","b":[1.5,true,null]}` {
		t.Errorf("Struct = %v", got)
	}
	// The same JSON, written another way, is kept; another one isn't.
	prior := types.StringValue("{\n  \"b\": [1.50, true, null],\n  \"a\": \"x\"\n}")
	if got := Struct(object, prior); got != prior {
		t.Errorf("Struct = %v, want the prior", got)
	}
	if got := Struct(object, types.StringValue(`{"a":"y"}`)); got.ValueString() == `{"a":"y"}` {
		t.Errorf("Struct = %v, want the API's", got)
	}
	for _, v := range []string{`null`, `"x"`, `1`, `[]`, `{}`, `{"a":{"b":[]}}`} {
		if got := Value(ValueToProto(types.StringValue(v)), types.StringNull()); got.ValueString() != v {
			t.Errorf("Value(%s) = %v", v, got)
		}
	}
	for _, v := range []string{`[]`, `[1,"x",{}]`} {
		if got := ListValue(ListValueToProto(types.StringValue(v)), types.StringNull()); got.ValueString() != v {
			t.Errorf("ListValue(%s) = %v", v, got)
		}
	}
	// Unset is null, while a value set to null is the string null.
	if got := Value(nil, types.StringNull()); !got.IsNull() {
		t.Errorf("Value(nil) = %v", got)
	}
	if got := Value(structpb.NewNullValue(), types.StringNull()); got.ValueString() != "null" {
		t.Errorf("Value(null) = %v", got)
	}
	if !Struct(nil, types.StringNull()).IsNull() || !ListValue(nil, types.StringNull()).IsNull() {
		t.Error("an unset struct or list value isn't null")
	}
	for _, v := range []types.String{types.StringNull(), types.StringUnknown(), types.StringValue("x"), types.StringValue("")} {
		if StructToProto(v) != nil || ValueToProto(v) != nil || ListValueToProto(v) != nil {
			t.Errorf("%v isn't nil", v)
		}
	}
	if StructToProto(types.StringValue("[]")) != nil || ListValueToProto(types.StringValue("{}")) != nil {
		t.Error("a value of the wrong type isn't nil")
	}
}
