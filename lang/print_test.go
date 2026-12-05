package lang

import (
	"encoding/hex"
	"strings"
	"testing"
)

// TestFormatUnhinted checks how atoms from CLVM, which carry no hint,
// print.
func TestFormatUnhinted(t *testing.T) {
	for _, tc := range []struct {
		hex  string
		want string
	}{
		{"", "()"},
		{"07", "7"},
		{"ff", "-1"},
		{"00", "0x00"},                    // not canonical
		{"3b9aca01", "1000000001"},        // an amount
		{"00e8d4a51000", "1000000000000"}, // 1 XCH, with a sign byte
		{"7fffffffffffffff", "9223372036854775807"},
		{"00ffffffffffffffff", "0x00ffffffffffffffff"}, // 9 bytes
		{"616263", `"abc"`},                            // text first
		{"0000cafe", "0x0000cafe"},
	} {
		a := Atom{Bytes: mustHex(t, tc.hex)}
		if got := Format(a); got != tc.want {
			t.Errorf("%s prints as %s, want %s", tc.hex, got, tc.want)
		}
	}
}

// TestHinted checks that a failure prints the actual value as the
// expected one is written.
func TestHinted(t *testing.T) {
	actual := List(Atom{Bytes: []byte{0x33}}, Atom{Bytes: []byte{0xca, 0xfe}}, Atom{Bytes: mustHex(t, strings.Repeat("ab", 32))}, Atom{Bytes: []byte("hi")})
	expected := List(Int64(51), Bytes([]byte{0xbe, 0xef}), Int64(1), String("ho"))
	got := Format(Hinted(&Result{Ok: true, Value: actual}, &Result{Ok: true, Value: expected}))
	want := `(ok (51 0xcafe 0x` + strings.Repeat("ab", 32) + ` "hi"))`
	if got != want {
		t.Errorf("hinted: %s\nwant:   %s", got, want)
	}
	if got, want := Format(actual), `(51 -13570 0x`+strings.Repeat("ab", 32)+` 26729)`; got != want {
		t.Errorf("unhinted: %s, want %s", got, want)
	}
}

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
