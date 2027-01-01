package config

import (
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestBeamStartsOffAndAtomicPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	c.Beam = true
	c.WhiteNits = 247
	c.Mask = false
	launch := ForLaunch(c)
	if launch.Beam || launch.WhiteNits != 247 || launch.Mask {
		t.Fatal("launch must only force the beam off", launch)
	}
	launch.Output = "DP-1 # beam"
	launch.AudioOffsetSeconds = -.2
	launch.AudioDeviceOffsets = map[string]float64{"Bluetooth # headphones": -.231, "wired": .015}
	if err := Save(path, launch); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(path)
	if err != nil || !reflect.DeepEqual(loaded, launch) {
		t.Fatal(loaded, launch, err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
	before, _ := os.ReadFile(path)
	bad := launch
	bad.Gain = 9
	if Save(path, bad) == nil {
		t.Fatal("invalid replacement saved")
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("failed save damaged existing configuration")
	}
}
func TestSignedAudioOffsetsAreStrict(t *testing.T) {
	for _, text := range []string{"audio_offset_seconds = NaN", "audio_offset_seconds = 11", `audio_device_offset."BT" = -11`, `audio_device_offset."" = 0`} {
		if _, err := Read(strings.NewReader(text)); err == nil {
			t.Fatal(text)
		}
	}
}

func TestCRTHzPersistsAndValidates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	c := Default()
	c.CRTHz = 120
	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil || got.CRTHz != 120 {
		t.Fatalf("crt_hz %v err %v", got.CRTHz, err)
	}
	for _, bad := range []float64{-1, math.NaN(), math.Inf(1), 5000} {
		c.CRTHz = bad
		if c.Validate() == nil {
			t.Fatalf("crt_hz %v accepted", bad)
		}
	}
}

// Every key Values reports must be written by Save, so no setting is lost on
// --save (review finding 3: pulldown was dropped).
func TestSaveWritesEveryKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	c := Default()
	c.Pulldown = !c.Pulldown
	c.AudioDeviceOffsets = map[string]float64{"wired": .015}
	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	written := map[string]bool{}
	for _, line := range strings.Split(string(text), "\n") {
		if k, _, ok := strings.Cut(line, " = "); ok {
			written[k] = true
		}
	}
	for k := range Values(c) {
		if !written[k] {
			t.Errorf("Save does not write %s", k)
		}
	}
	got, err := Load(path)
	if err != nil || !reflect.DeepEqual(got, c) {
		t.Fatalf("round trip: %v\n got %+v\nwant %+v", err, got, c)
	}
}

func TestVolumePersistsAndValidates(t *testing.T) {
	if Default().Volume != 1 {
		t.Fatalf("default volume %v, want unity", Default().Volume)
	}
	path := filepath.Join(t.TempDir(), "config.toml")
	c := Default()
	c.Volume = .35
	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil || got.Volume != .35 {
		t.Fatalf("volume %v err %v", got.Volume, err)
	}
	for _, bad := range []string{"volume = -0.1", "volume = NaN", "volume = loud"} {
		if _, err := Read(strings.NewReader(bad)); err == nil {
			t.Fatalf("%s accepted", bad)
		}
	}
	for _, ok := range []string{"volume = 0", "volume = 1"} {
		if _, err := Read(strings.NewReader(ok)); err != nil {
			t.Fatalf("%s: %v", ok, err)
		}
	}
	// Above 100 % clamps to 1 (an old config's 1.5), never an error.
	for _, loud := range []string{"volume = 1.5", "volume = 1.6", "volume = 9"} {
		if c, err := Read(strings.NewReader(loud)); err != nil || c.Volume != 1 {
			t.Fatalf("%s: volume %v err %v, want clamped to 1", loud, c.Volume, err)
		}
	}
	for _, tc := range [][2]float64{{-1, 0}, {0, 0}, {.5, .5}, {1.5, 1}, {9, 1}, {math.NaN(), 1}, {math.Inf(1), 1}} {
		if got := ClampVolume(tc[0]); got != tc[1] {
			t.Errorf("ClampVolume(%v) = %v, want %v", tc[0], got, tc[1])
		}
	}
}
