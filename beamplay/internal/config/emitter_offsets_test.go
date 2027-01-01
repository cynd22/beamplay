package config

import (
	"reflect"
	"slices"
	"testing"
)

func TestEmitterPresetOnlyAddsReferenceLayout(t *testing.T) {
	base, err := Load("../../presets/sd480.toml")
	if err != nil {
		t.Fatal(err)
	}
	if base.EmitterLayout || base.EmitterX != ([3]float64{}) || base.EmitterY != ([3]float64{}) {
		t.Fatalf("SD 480 emitter layout enabled: %+v", base)
	}
	ref, err := Load("../../presets/look/sd480-qd-oled.toml")
	if err != nil {
		t.Fatal(err)
	}
	if !ref.EmitterLayout || ref.EmitterX != ([3]float64{.25, 0, -.25}) || ref.EmitterY != ([3]float64{.18, -.18, .18}) {
		t.Fatalf("incorrect reference offsets: %t %v %v", ref.EmitterLayout, ref.EmitterX, ref.EmitterY)
	}
	live, fixed := LiveMismatch(base, ref)
	if len(fixed) != 0 || !slices.Contains(live, "emitter_layout") || len(live) != 6 {
		t.Fatalf("unexpected switch keys: live %v, fixed %v", live, fixed)
	}
	ref.EmitterLayout, ref.EmitterX, ref.EmitterY = base.EmitterLayout, base.EmitterX, base.EmitterY
	if !reflect.DeepEqual(base, ref) {
		t.Fatalf("preset changed other settings: %v", Differing(base, ref))
	}
}
