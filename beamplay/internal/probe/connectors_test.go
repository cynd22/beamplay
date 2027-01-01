package probe

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func fakeMonitor(t *testing.T, root, dir, status, model string, hdr bool) {
	t.Helper()
	edid := edidWith()
	if hdr {
		edid = edidWith([]byte{0xe6, 0x06, 0x0d, 0x01, 0x67, 0x4f, 0x02})
	}
	if model != "" {
		copy(edid[72:], append([]byte{0, 0, 0, 0xfc, 0}, (model + "\n            ")[:13]...))
	}
	d := filepath.Join(root, dir)
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"status": []byte(status + "\n"), "edid": edid} {
		if err := os.WriteFile(filepath.Join(d, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOnlyHDRMonitorIsChosenWhateverItsName(t *testing.T) {
	root := t.TempDir()
	fakeMonitor(t, root, "card0-DP-1", "connected", "OFFICE", false)
	fakeMonitor(t, root, "card0-HDMI-A-2", "connected", "HDR TV", true)
	fakeMonitor(t, root, "card0-DP-3", "disconnected", "", true)
	got, err := OnlyHDR(connectorsIn(root))
	if err != nil || got.Name != "HDMI-A-2" || got.Model != "HDR TV" {
		t.Fatalf("chose %+v, %v", got, err)
	}
}

func TestUnclearMonitorChoiceListsThemInsteadOfGuessing(t *testing.T) {
	for name, hdr := range map[string]bool{"two HDR": true, "no HDR": false} {
		root := t.TempDir()
		fakeMonitor(t, root, "card0-DP-1", "connected", "LEFT", hdr)
		fakeMonitor(t, root, "card0-DP-2", "connected", "RIGHT", hdr)
		_, err := OnlyHDR(connectorsIn(root))
		if err == nil {
			t.Fatalf("%s: guessed", name)
		}
		for _, want := range []string{"--output", "BEAMPLAY_OUTPUT", "DP-1", "LEFT", "DP-2", "RIGHT"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: %q missing from: %v", name, want, err)
			}
		}
	}
	if _, err := OnlyHDR(nil); err == nil {
		t.Fatal("no monitor at all was accepted")
	}
}

func TestMonitorNameSharedByTwoCardsIsRefused(t *testing.T) {
	root := t.TempDir()
	fakeMonitor(t, root, "card0-DP-1", "connected", "DESK", false)
	fakeMonitor(t, root, "card10-DP-1", "connected", "HDR TV", true)
	fakeMonitor(t, root, "card0-DP-2", "connected", "SIDE", false)
	list := connectorsIn(root)
	if got, err := OnlyHDR(list); err == nil || !strings.Contains(err.Error(), "two graphics cards") {
		t.Fatalf("chose %+v, %v", got, err)
	}
	if err := CheckName("DP-1", list); err == nil {
		t.Fatal("the shared name was accepted when given by hand")
	}
	if err := CheckName("DP-2", list); err != nil {
		t.Fatal(err)
	}
}

func TestUnrelatedDuplicateDoesNotHideUniqueHDR(t *testing.T) {
	list := []Connector{{Name: "DP-1"}, {Name: "DP-1"}, {Name: "HDMI-A-1", HDR: true}}
	if got, err := OnlyHDR(list); err != nil || got.Name != "HDMI-A-1" {
		t.Fatalf("chose %+v: %v", got, err)
	}
}

func TestDisconnectedCardCannotSupplyAnotherMonitorsPeak(t *testing.T) {
	root := t.TempDir()
	fakeMonitor(t, root, "card10-DP-1", "disconnected", "OLD", true)
	fakeMonitor(t, root, "card2-DP-1", "connected", "DESK", false)
	if n, err := connectorPeak("DP-1", connectorsIn(root)); err == nil {
		t.Fatalf("borrowed %g nits from disconnected port", n)
	}
	fakeMonitor(t, root, "card2-DP-1", "connected", "DESK", true)
	if n, err := connectorPeak("DP-1", connectorsIn(root)); err != nil || n <= 0 {
		t.Fatalf("lost connected peak %g: %v", n, err)
	}
	fakeMonitor(t, root, "card10-DP-1", "connected", "OTHER", false)
	if _, err := connectorPeak("DP-1", connectorsIn(root)); err == nil {
		t.Fatal("ambiguous peak accepted")
	}
}

func TestMatchingHDRNamesCannotBeResolvedWithOutputFlag(t *testing.T) {
	list := []Connector{{Name: "DP-1", HDR: true}, {Name: "DP-1", HDR: true}}
	if _, err := OnlyHDR(list); err == nil || !strings.Contains(err.Error(), "two graphics cards") {
		t.Fatalf("need to unplug one, got %v", err)
	}
}

func TestDirectDisplayNeedsNoPlasma(t *testing.T) {
	list := []Connector{{Name: "DP-2"}, {Name: "HDMI-A-1", HDR: true, PeakNits: 1000}, {Name: "DP-3", HDR: true, PeakNits: 250}}
	got := withConnectors(Report{}, list).Outputs
	want := []Output{{Name: "DP-2", HDR: "incapable"}, {Name: "HDMI-A-1", HDR: "capable", ReferenceNits: 270, PeakNits: 400}, {Name: "DP-3", HDR: "capable", ReferenceNits: 250, PeakNits: 250}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v", got)
	}
	// Plasma knows better where it answers: its HDR switch and brightness.
	plasma := Report{Outputs: []Output{{Name: "DP-1", HDR: "enabled", PeakNits: 600}}}
	if got := withConnectors(plasma, list).Outputs; len(got) != 1 || got[0].PeakNits != 600 {
		t.Fatalf("%+v", got)
	}
	twins := []Connector{{Name: "DP-1", HDR: true, PeakNits: 500}, {Name: "DP-1"}}
	if got := withConnectors(Report{}, twins).Outputs; len(got) != 0 {
		t.Fatalf("offered a name two cards share: %+v", got)
	}
}
