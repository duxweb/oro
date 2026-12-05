package syncdiff

import (
	"testing"

	"github.com/duxweb/oro/internal/meta"
)

func TestUnsafeColumnChangeRejectsNarrowing(t *testing.T) {
	cases := []struct {
		name    string
		current meta.ColumnSpec
		target  meta.ColumnSpec
	}{
		{"integer width", meta.ColumnSpec{Type: "int64"}, meta.ColumnSpec{Type: "int32"}},
		{"int32 narrowing", meta.ColumnSpec{Type: "int32"}, meta.ColumnSpec{Type: "int16"}},
		{"pg int4 narrowing", meta.ColumnSpec{Type: "int4"}, meta.ColumnSpec{Type: "int16"}},
		{"pg int8 narrowing", meta.ColumnSpec{Type: "int8"}, meta.ColumnSpec{Type: "int4"}},
		{"unsigned range", meta.ColumnSpec{Type: "uint32"}, meta.ColumnSpec{Type: "int32"}},
		{"string size", meta.ColumnSpec{Type: "string", Size: 255, SizeSet: true}, meta.ColumnSpec{Type: "string", Size: 128, SizeSet: true}},
		{"decimal precision", meta.ColumnSpec{Type: "decimal", Precision: 12, Scale: 2}, meta.ColumnSpec{Type: "decimal", Precision: 10, Scale: 2}},
		{"decimal integer range", meta.ColumnSpec{Type: "decimal", Precision: 12, Scale: 2}, meta.ColumnSpec{Type: "decimal", Precision: 12, Scale: 3}},
		{"enum values", meta.ColumnSpec{Type: "enum", EnumValues: []string{"open", "paid"}}, meta.ColumnSpec{Type: "enum", EnumValues: []string{"open"}}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if !unsafeColumnChange(test.current, test.target) {
				t.Fatal("narrowing change was accepted")
			}
		})
	}
}

func TestUnsafeColumnChangeAllowsWidening(t *testing.T) {
	cases := []struct {
		name    string
		current meta.ColumnSpec
		target  meta.ColumnSpec
	}{
		{"integer width", meta.ColumnSpec{Type: "int32"}, meta.ColumnSpec{Type: "int64"}},
		{"string size", meta.ColumnSpec{Type: "string", Size: 50, SizeSet: true}, meta.ColumnSpec{Type: "string", Size: 100, SizeSet: true}},
		{"decimal precision", meta.ColumnSpec{Type: "decimal", Precision: 8, Scale: 2}, meta.ColumnSpec{Type: "decimal", Precision: 10, Scale: 2}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if unsafeColumnChange(test.current, test.target) {
				t.Fatal("widening change was rejected")
			}
		})
	}
}

func TestUnsafeColumnChangeAllowsGenericIntegerType(t *testing.T) {
	if unsafeColumnChange(meta.ColumnSpec{Type: "integer", Primary: true}, meta.ColumnSpec{Type: "uint64", Primary: true}) {
		t.Fatal("generic integer type was treated as a known 32-bit range")
	}
}
