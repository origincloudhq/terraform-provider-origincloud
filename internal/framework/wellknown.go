package framework

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"google.golang.org/genproto/googleapis/type/date"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Timestamps and durations are strings in their JSON form, which the API
// itself uses: RFC 3339 for a google.protobuf.Timestamp, such as
// 2026-11-01T12:00:00Z, and seconds for a google.protobuf.Duration, such as
// 90s or 1.5s. An unset field is null. A value the configuration wrote
// differently, such as with another time zone, is kept while it is the
// same instant or length.
//
// A google.protobuf.Struct, Value or ListValue has no fixed type, so it is a
// string of its JSON, compact and with sorted keys. An unset field is null; a
// Value set to null is the string null. A configured string is kept while it
// is the same JSON value, however it is spaced or ordered. JSON numbers are
// doubles in these messages, so an integer beyond 2^53 is rounded.

// Timestamp returns a timestamp field as a string attribute.
func Timestamp(p *timestamppb.Timestamp, prior types.String) types.String {
	return wellKnown(p, prior, TimestampToProto)
}

// Duration returns a duration field as a string attribute.
func Duration(p *durationpb.Duration, prior types.String) types.String {
	return wellKnown(p, prior, DurationToProto)
}

func wellKnown[P interface {
	proto.Message
	comparable
}](p P, prior types.String, toProto func(types.String) P) types.String {
	var nilP P
	if p == nilP {
		return types.StringNull()
	}
	if same := toProto(prior); same != nilP && proto.Equal(same, p) {
		return prior
	}
	encoded, err := protojson.Marshal(p)
	if err != nil {
		return types.StringNull() // an invalid message from the API
	}
	s, _ := strconv.Unquote(string(encoded))
	return types.StringValue(s)
}

// Struct returns a struct field as a string attribute.
func Struct(p *structpb.Struct, prior types.String) types.String {
	return jsonString(p, prior, StructToProto, (*structpb.Struct).AsMap)
}

// Value returns a value field as a string attribute.
func Value(p *structpb.Value, prior types.String) types.String {
	return jsonString(p, prior, ValueToProto, (*structpb.Value).AsInterface)
}

// ListValue returns a list value field as a string attribute.
func ListValue(p *structpb.ListValue, prior types.String) types.String {
	return jsonString(p, prior, ListValueToProto, (*structpb.ListValue).AsSlice)
}

// jsonString writes p's Go value with encoding/json, as protojson varies its
// spacing on purpose.
func jsonString[P interface {
	proto.Message
	comparable
}, V any](p P, prior types.String, toProto func(types.String) P, goValue func(P) V) types.String {
	var nilP P
	if p == nilP {
		return types.StringNull()
	}
	if same := toProto(prior); same != nilP && proto.Equal(same, p) {
		return prior
	}
	encoded, err := json.Marshal(goValue(p))
	if err != nil {
		return types.StringNull() // an invalid message from the API
	}
	return types.StringValue(string(encoded))
}

// Date returns a google.type.Date field as a string attribute, as
// 2026-11-01. A date without a year, month or day, a recurring or partial
// one, is null.
func Date(p *date.Date, prior types.String) types.String {
	if p == nil || p.GetYear() == 0 || p.GetMonth() == 0 || p.GetDay() == 0 {
		return types.StringNull()
	}
	return types.StringValue(fmt.Sprintf("%04d-%02d-%02d", p.GetYear(), p.GetMonth(), p.GetDay()))
}

// TimestampToProto returns a string attribute as a timestamp field; nil
// when it is null, unknown or invalid.
func TimestampToProto(v types.String) *timestamppb.Timestamp {
	return parseWellKnown(v, &timestamppb.Timestamp{})
}

// DurationToProto returns a string attribute as a duration field; nil
// when it is null, unknown or invalid.
func DurationToProto(v types.String) *durationpb.Duration {
	return parseWellKnown(v, &durationpb.Duration{})
}

// StructToProto returns a string attribute as a struct field; nil when it
// is null, unknown or not a JSON object.
func StructToProto(v types.String) *structpb.Struct {
	return parseJSON(v, &structpb.Struct{})
}

// ValueToProto returns a string attribute as a value field; nil when it is
// null, unknown or not JSON.
func ValueToProto(v types.String) *structpb.Value {
	return parseJSON(v, &structpb.Value{})
}

// ListValueToProto returns a string attribute as a list value field; nil
// when it is null, unknown or not a JSON array.
func ListValueToProto(v types.String) *structpb.ListValue {
	return parseJSON(v, &structpb.ListValue{})
}

func parseJSON[P proto.Message](v types.String, p P) P {
	var nilP P
	if v.IsNull() || v.IsUnknown() {
		return nilP
	}
	if err := protojson.Unmarshal([]byte(v.ValueString()), p); err != nil {
		return nilP
	}
	return p
}

// DateToProto returns a string attribute as a date field; nil when it is
// null, unknown or invalid.
func DateToProto(v types.String) *date.Date {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	t, err := time.Parse(time.DateOnly, v.ValueString())
	if err != nil {
		return nil
	}
	return &date.Date{Year: int32(t.Year()), Month: int32(t.Month()), Day: int32(t.Day())}
}

func parseWellKnown[P proto.Message](v types.String, p P) P {
	var nilP P
	if v.IsNull() || v.IsUnknown() {
		return nilP
	}
	if err := protojson.Unmarshal([]byte(strconv.Quote(v.ValueString())), p); err != nil {
		return nilP
	}
	return p
}

// TimestampFormat validates that a string attribute is an RFC 3339
// timestamp, as a timestamp field takes it.
func TimestampFormat() validator.String {
	return formatValidator{"an RFC 3339 timestamp, such as 2026-11-01T12:00:00Z", func(v types.String) bool { return TimestampToProto(v) != nil }}
}

// DateFormat validates that a string attribute is a calendar date, as a
// date field takes it.
func DateFormat() validator.String {
	return formatValidator{"a calendar date, such as 2026-11-01", func(v types.String) bool { return DateToProto(v) != nil }}
}

// DurationFormat validates that a string attribute is a duration in
// seconds, as a duration field takes it.
func DurationFormat() validator.String {
	return formatValidator{"a duration in seconds, such as 90s or 1.5s", func(v types.String) bool { return DurationToProto(v) != nil }}
}

// StructFormat validates that a string attribute is a JSON object, as a
// struct field takes it.
func StructFormat() validator.String {
	return formatValidator{"a JSON object", func(v types.String) bool { return StructToProto(v) != nil }}
}

// ValueFormat validates that a string attribute is JSON, as a value field
// takes it.
func ValueFormat() validator.String {
	return formatValidator{"JSON, such as jsonencode writes", func(v types.String) bool { return ValueToProto(v) != nil }}
}

// ListValueFormat validates that a string attribute is a JSON array, as a
// list value field takes it.
func ListValueFormat() validator.String {
	return formatValidator{"a JSON array", func(v types.String) bool { return ListValueToProto(v) != nil }}
}

type formatValidator struct {
	description string
	valid       func(types.String) bool
}

func (v formatValidator) Description(context.Context) string {
	return "value must be " + v.description
}

func (v formatValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v formatValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() || v.valid(req.ConfigValue) {
		return
	}
	resp.Diagnostics.AddAttributeError(req.Path, "Invalid value", fmt.Sprintf("%s, got %q", v.Description(ctx), req.ConfigValue.ValueString()))
}

// Fields with explicit presence (proto3 optional) are pointers in the SDK:
// unset, nil, is null.

func PresentString(p *string) types.String {
	if p == nil {
		return types.StringNull()
	}
	return types.StringValue(*p)
}

func PresentInt32(p *int32) types.Int64 {
	if p == nil {
		return types.Int64Null()
	}
	return types.Int64Value(int64(*p))
}

func PresentInt64(p *int64) types.Int64 {
	if p == nil {
		return types.Int64Null()
	}
	return types.Int64Value(*p)
}

func PresentBool(p *bool) types.Bool {
	if p == nil {
		return types.BoolNull()
	}
	return types.BoolValue(*p)
}

// An enum is an SDK enum type.
type enum interface {
	~int32
	String() string
}

// ChosenEnum returns an optional enum field the API may choose as a string
// attribute: null while the API has chosen none (the zero value).
func ChosenEnum[E enum](e E) types.String {
	if e == 0 {
		return types.StringNull()
	}
	return types.StringValue(e.String())
}

func PresentEnum[E enum](p *E) types.String {
	if p == nil {
		return types.StringNull()
	}
	return types.StringValue((*p).String())
}

func StringPtr(v types.String) *string {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	return proto.String(v.ValueString())
}

func Int32Ptr(v types.Int64) *int32 {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	return proto.Int32(int32(v.ValueInt64()))
}

func Int64Ptr(v types.Int64) *int64 {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	return proto.Int64(v.ValueInt64())
}

func BoolPtr(v types.Bool) *bool {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	return proto.Bool(v.ValueBool())
}

// EnumPtr returns a string attribute as an enum field with explicit
// presence, the enum's values by name being values.
func EnumPtr[E enum](v types.String, values map[string]int32) *E {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	e := E(values[v.ValueString()])
	return &e
}

// Kept returns the value of an output-only field the API answers with only
// once, such as a generated private key in the create's response: the
// prior value while the API answers with none.
func Kept(prior types.String, value string) types.String {
	switch {
	case value != "":
		return types.StringValue(value)
	case prior.IsUnknown():
		return types.StringNull()
	default:
		return prior
	}
}

// IsSet says that an attribute is set: neither null nor unknown.
func IsSet(v attr.Value) bool { return !v.IsNull() && !v.IsUnknown() }

// Is says that v, a oneof's value, holds the member whose wrapper type is
// W.
func Is[W any](v any) bool {
	_, ok := v.(W)
	return ok
}

// When returns a if cond, else b: a oneof member's value when it is the one
// the oneof holds, null otherwise.
func When[T attr.Value](cond bool, a, b T) T {
	if cond {
		return a
	}
	return b
}
