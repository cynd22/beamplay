package config

import (
	"strings"
	"testing"
)

// Per-device offsets are named by the audio device, and real names have
// blanks (and may have '#'): Edit takes them as Values spells them, and the
// rest of the file is kept.
func TestEditDeviceOffsetWithBlanksInName(t *testing.T) {
	base := "# mine\nvolume = 0.8 # quiet\naudio_device_offset.\"BT # one\" = -0.2\n"
	text, c, errs := Edit(base, []Assignment{
		{`audio_device_offset."USB DAC"`, "0.04"},
		{`audio_device_offset."BT # one"`, "0.1"},
	})
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	if c.AudioDeviceOffsets["USB DAC"] != 0.04 || c.AudioDeviceOffsets["BT # one"] != 0.1 {
		t.Fatalf("offsets %v", c.AudioDeviceOffsets)
	}
	want := "# mine\nvolume = 0.8 # quiet\naudio_device_offset.\"BT # one\" = 0.1\naudio_device_offset.\"USB DAC\" = 0.04\n"
	if text != want {
		t.Fatalf("text\n%s\nwant\n%s", text, want)
	}
	for _, bad := range []string{`audio_device_offset."open`, "white nits", "mask#", "a=b"} {
		if _, _, errs := Edit(base, []Assignment{{bad, "1"}}); len(errs) == 0 || !strings.Contains(errs[0].Error(), "invalid characters") {
			t.Errorf("%s: %v", bad, errs)
		}
	}
}
