package control

import (
	"encoding/json"
	"reflect"
	"testing"
)

// Every accepted request must remain valid JSON and preserve its fields
// through another encode/decode cycle.
func FuzzRequestRoundTrip(f *testing.F) {
	for _, s := range []string{`{"cmd":"load","sub_track":"sidecar"}`, `null`, `{"cmd":"seek","by":1e300}`, `{"id":{"x":1},"cmd":"pause"}`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		r, err := DecodeRequest([]byte(s))
		if err != nil {
			return
		}
		wire := Line(r)
		if !json.Valid(wire) {
			t.Fatalf("invalid JSON: %q", wire)
		}
		got, err := DecodeRequest(wire)
		if err != nil {
			t.Fatal(err)
		}
		a, _ := json.Marshal(r)
		b, _ := json.Marshal(got)
		if !reflect.DeepEqual(a, b) {
			t.Fatalf("unstable round trip: %s -> %s", a, b)
		}
	})
}
