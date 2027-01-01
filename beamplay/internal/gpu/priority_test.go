package gpu

import (
	"beamplay/internal/testenv"
	"testing"
)

func TestPriorityNegotiationWithoutGPU(t *testing.T) {
	if line := testPriorityNegotiation(); line != 0 {
		t.Fatalf("native priority fault-injection check failed at priority_checks.c:%d", line)
	}
}
func TestPriorityValuesWithoutGPU(t *testing.T) {
	for value, want := range map[string]int{"": 0, "default": 0, "high": 1, "realtime": 2} {
		got, err := ParsePriority(value)
		if err != nil || got != want {
			t.Fatalf("%q: %d, %v", value, got, err)
		}
	}
	if _, err := NewWithOptions(Options{Priority: "invalid"}); err == nil {
		t.Fatal("invalid priority reached native device creation")
	}
}
func TestPriorityDeviceCreation(t *testing.T) {
	testenv.RequireGPU(t)
	for _, tc := range []struct {
		name, value string
		trace       bool
	}{
		{"default", "default", false}, {"high", "high", false},
		{"realtime", "realtime", false}, {"high-with-existing-resolver", "high", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			value := tc.value
			if tc.trace {
				t.Setenv("BEAMPLAY_VULKAN_SUBMIT_TRACE", "1")
			}
			d, err := NewWithOptions(Options{Priority: value, Validation: true})
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			s := d.PriorityStatus()
			t.Logf("%s: %+v", d.Name(), s)
			if s.Requested != value {
				t.Fatal(s)
			}
			if value != "default" && (s.Reason == "" || s.Reason == "device-creation-not-reached") {
				t.Fatal("priority request did not reach the creation hook", s)
			}
			families, strict, err := d.QueuePriorities()
			if err != nil {
				t.Fatal(err)
			}
			supported := strict && HasSysNice() && value != "default"
			for _, family := range families {
				if family.Flags&3 == 0 { // graphics / compute
					continue
				}
				found := false
				for _, priority := range family.Priorities {
					found = found || priority == value
				}
				supported = supported && found
			}
			if supported && s.Granted != value {
				t.Fatal("advertised and permitted priority was not accepted", s)
			}
			if value == "default" && (s.Attempted || s.Granted != "default") {
				t.Fatal(s)
			}
			if !HasSysNice() && s.Granted != "default" {
				t.Fatal("claimed an unverified elevated priority", s)
			}
			if s.Granted != "default" && (!s.Strict || !s.CapSysNice) {
				t.Fatal(s)
			}
			if d.Diagnostics().ValidationErrors != 0 {
				t.Fatal("Vulkan validation errors")
			}
		})
	}
}

func TestPriorityQueueFamilies(t *testing.T) {
	testenv.RequireGPU(t)
	d, err := New()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	families, strict, err := d.QueuePriorities()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("device=%s strict_supported=%t cap_sys_nice=%t", d.Name(), strict, HasSysNice())
	for i, family := range families {
		t.Logf("family=%d flags=0x%x queues=%d advertised_priorities=%v", i, family.Flags, family.Queues, family.Priorities)
	}
}
