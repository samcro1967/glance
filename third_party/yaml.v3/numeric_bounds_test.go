package yaml

import (
	"math"
	"strconv"
	"testing"
)

func TestNumericSignedBounds(t *testing.T) {
	cases := []struct {
		input string
		want  int64
		valid bool
	}{
		{"9223372036854775807", math.MaxInt64, true},
		{"-9223372036854775808", math.MinInt64, true},
		{"9223372036854774784.0", 9223372036854774784, true},
		{"-9223372036854775808.0", math.MinInt64, true},
		{"9223372036854775808.0", 0, false},
		{"-9223372036854777856.0", 0, false},
		{"-1e30", 0, false},
		{"1e30", 0, false},
		{".inf", 0, false},
		{"-.inf", 0, false},
		{".nan", 0, false},
		{"1.5", 1, true},
		{"-1.5", -1, true},
		{"0.0", 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.input, func(t *testing.T) {
			var got int64
			err := Unmarshal([]byte(tc.input), &got)
			if tc.valid {
				if err != nil || got != tc.want {
					t.Fatalf("got %d, err=%v; want %d", got, err, tc.want)
				}
			} else if err == nil {
				t.Fatalf("invalid conversion accepted: %d", got)
			}
		})
	}
}

func TestNumericUnsignedBounds(t *testing.T) {
	cases := []struct {
		input string
		want  uint64
		valid bool
	}{
		{"18446744073709551615", math.MaxUint64, true},
		{"18446744073709549568.0", 18446744073709549568, true},
		{"9223372036854775808.0", 9223372036854775808, true},
		{"18446744073709551616.0", 0, false},
		{"-1.0", 0, false},
		{"-1.5", 0, false},
		{"-1e30", 0, false},
		{"1e30", 0, false},
		{".inf", 0, false},
		{"-.inf", 0, false},
		{".nan", 0, false},
		{"1.5", 1, true},
		{"0.0", 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.input, func(t *testing.T) {
			var got uint64
			err := Unmarshal([]byte(tc.input), &got)
			if tc.valid {
				if err != nil || got != tc.want {
					t.Fatalf("got %d, err=%v; want %d", got, err, tc.want)
				}
			} else if err == nil {
				t.Fatalf("invalid conversion accepted: %d", got)
			}
		})
	}
}

func TestNumericNativeIntegerResolution(t *testing.T) {
	values := []int64{
		math.MinInt64,
		math.MinInt32 - 1,
		math.MinInt32,
		-42,
		0,
		42,
		math.MaxInt32,
		math.MaxInt32 + 1,
		math.MaxInt64,
	}
	formats := []struct {
		prefix string
		base   int
	}{
		{"", 10},
		{"0b", 2},
		{"0o", 8},
		{"0x", 16},
	}
	for _, value := range values {
		for _, format := range formats {
			digits := strconv.FormatInt(value, format.base)
			input := format.prefix + digits
			if value < 0 {
				input = "-" + format.prefix + digits[1:]
			}
			t.Run(input, func(t *testing.T) {
				var got interface{}
				if err := Unmarshal([]byte(input), &got); err != nil {
					t.Fatal(err)
				}
				if value >= math.MinInt && value <= math.MaxInt {
					native, ok := got.(int)
					if !ok || int64(native) != value {
						t.Fatalf("got %T %v; want int %d", got, got, value)
					}
				} else {
					wide, ok := got.(int64)
					if !ok || wide != value {
						t.Fatalf("got %T %v; want int64 %d", got, got, value)
					}
				}
			})
		}
	}
}

func TestNumericUnsignedToSignedBounds(t *testing.T) {
	for _, base := range []int{10, 16, 2, 8} {
		prefix := map[int]string{10: "", 16: "0x", 2: "0b", 8: "0o"}[base]
		for _, value := range []uint64{1 << 63, math.MaxUint64} {
			input := prefix + strconv.FormatUint(value, base)
			t.Run(input, func(t *testing.T) {
				var signed int64
				if err := Unmarshal([]byte(input), &signed); err == nil {
					t.Fatalf("unsigned overflow accepted: %d", signed)
				}
				var unsigned uint64
				if err := Unmarshal([]byte(input), &unsigned); err != nil || unsigned != value {
					t.Fatalf("unsigned decode: got %d, err=%v; want %d", unsigned, err, value)
				}
			})
		}
	}
}
