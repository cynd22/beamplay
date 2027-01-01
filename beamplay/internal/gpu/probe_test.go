package gpu

import "testing"

func TestProbeInfoWithoutSurface(t *testing.T) {
	d := device(t)
	info := d.ProbeInfo()
	if info.Name == "" || info.DriverName == "" || info.DriverInfo == "" || info.APIVersion == 0 {
		t.Fatalf("incomplete headless physical-device probe: %+v", info)
	}
	if again := d.ProbeInfo(); again != info {
		t.Fatalf("physical-device capabilities changed during read-only probe: %+v -> %+v", info, again)
	}
	t.Logf("physical_device=%+v", info)
}
