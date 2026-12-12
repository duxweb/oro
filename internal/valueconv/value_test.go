package valueconv

import (
	"math"
	"testing"
)

func TestNumericDriverBytes(t *testing.T) {
	if got, err := Int64([]byte("-9223372036854775808")); err != nil || got != math.MinInt64 {
		t.Errorf("signed bytes: %d, %v", got, err)
	}
	if got, err := Uint64([]byte("18446744073709551615")); err != nil || got != math.MaxUint64 {
		t.Errorf("unsigned bytes: %d, %v", got, err)
	}
	if got, err := Float64([]byte("17.25")); err != nil || got != 17.25 {
		t.Errorf("decimal bytes: %v, %v", got, err)
	}
	if got, err := Bool([]byte("1")); err != nil || !got {
		t.Errorf("boolean bytes: %t, %v", got, err)
	}
	for _, s := range []string{"", "invalid", "-1", "18446744073709551616", "0.1"} {
		if _, err := Uint64([]byte(s)); err == nil {
			t.Errorf("accepted invalid unsigned %q", s)
		}
	}
	for _, s := range []string{"", "invalid", "9223372036854775808", "3.14"} {
		if _, err := Int64([]byte(s)); err == nil {
			t.Errorf("accepted invalid integer %q", s)
		}
	}
}
