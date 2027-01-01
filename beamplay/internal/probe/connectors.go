package probe

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Connector is one connected monitor as the kernel lists it. Reading it needs
// no desktop, so it also works on a text console.
type Connector struct {
	Name     string // "DP-1": what --output takes
	Model    string // from the EDID; "" if it gives none
	PeakNits float64
	HDR      bool // the EDID gives an HDR peak, which direct mode requires
}

const drmClass = "/sys/class/drm"

var connectorDir = regexp.MustCompile(`^card[0-9]+-(.+)$`)

// Connectors lists the connected monitors by name.
func Connectors() []Connector { return connectorsIn(drmClass) }

func connectorsIn(root string) []Connector {
	dirs, _ := filepath.Glob(filepath.Join(root, "card*-*"))
	var out []Connector
	for _, d := range dirs {
		m := connectorDir.FindStringSubmatch(filepath.Base(d))
		status, err := os.ReadFile(filepath.Join(d, "status"))
		if m == nil || err != nil || strings.TrimSpace(string(status)) != "connected" {
			continue
		}
		c := Connector{Name: m[1]}
		if edid, err := os.ReadFile(filepath.Join(d, "edid")); err == nil {
			c.Model = edidModel(edid)
			c.PeakNits, c.HDR = EDIDPeakNits(edid)
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// edidModel reads the product name descriptor (tag 0xFC) of the base block.
func edidModel(edid []byte) string {
	if len(edid) < 128 {
		return ""
	}
	for i := 54; i+18 <= 126; i += 18 {
		if d := edid[i : i+18]; d[0] == 0 && d[1] == 0 && d[3] == 0xfc {
			name, _, _ := strings.Cut(string(d[5:]), "\n")
			return strings.TrimSpace(name)
		}
	}
	return ""
}

// OnlyHDR picks the monitor for direct mode when none was named: the one
// connected monitor with an HDR peak. With none or several it refuses and
// lists what is connected, so that the beam never starts on a guess.
func OnlyHDR(list []Connector) (Connector, error) {
	var hdr []Connector
	for _, c := range list {
		if c.HDR {
			hdr = append(hdr, c)
		}
	}
	if len(hdr) == 1 {
		if err := CheckName(hdr[0].Name, list); err != nil {
			return Connector{}, err
		}
		return hdr[0], nil
	}
	why := "none of the connected monitors reports HDR"
	if len(hdr) > 1 {
		// Naming a port cannot help if every HDR monitor has the same name.
		same := true
		for _, c := range hdr[1:] {
			if c.Name != hdr[0].Name {
				same = false
				break
			}
		}
		if same {
			return Connector{}, sharedNameError(hdr[0].Name, list)
		}
		why = "more than one connected monitor reports HDR"
	}
	return Connector{}, fmt.Errorf("choose a monitor with --output NAME, or for kms-play with BEAMPLAY_OUTPUT=NAME: %s\n%s", why, FormatConnectors(list))
}

func sharedNameError(name string, list []Connector) error {
	return fmt.Errorf("two graphics cards each have a monitor called %s, and direct display cannot tell them apart: unplug one, or play in a window\n%s", name, FormatConnectors(list))
}

// CheckName refuses a monitor name that two graphics cards share.
func CheckName(name string, list []Connector) error {
	n := 0
	for _, c := range list {
		if c.Name == name {
			n++
		}
	}
	if n > 1 {
		return sharedNameError(name, list)
	}
	return nil
}

// FormatConnectors is the table `beamplay monitors` prints.
func FormatConnectors(list []Connector) string {
	if len(list) == 0 {
		return "No connected monitor found in " + drmClass + "."
	}
	var b strings.Builder
	for _, c := range list {
		model, hdr := c.Model, "no HDR reported"
		if model == "" {
			model = "unnamed"
		}
		if c.HDR {
			hdr = fmt.Sprintf("HDR, peak %.0f nits", c.PeakNits)
		}
		fmt.Fprintf(&b, "  %-10s %-16s %s\n", c.Name, model, hdr)
	}
	return strings.TrimRight(b.String(), "\n")
}

// Brightness for direct display when no desktop names any, as kms-play uses:
// a cautious white and peak, never above what the monitor reports.
const (
	DefaultReferenceNits = 270
	DefaultPeakNits      = 400
)

// ForDirect is ReadOnly for a start in direct display. That mode needs no
// desktop, so where KScreen describes no monitor (GNOME, Sway, no desktop at
// all) the kernel's list stands in. HDR is then "capable": what the monitor
// can do, not what a desktop has switched on.
func ForDirect() Report { return withConnectors(ReadOnly(), Connectors()) }

func withConnectors(r Report, list []Connector) Report {
	if len(r.Outputs) > 0 {
		return r
	}
	for _, c := range list {
		if CheckName(c.Name, list) != nil {
			continue // two cards share this name: direct display refuses it
		}
		o := Output{Name: c.Name, HDR: "incapable"}
		if c.HDR {
			o.HDR = "capable"
			o.PeakNits = min(DefaultPeakNits, c.PeakNits)
			o.ReferenceNits = min(DefaultReferenceNits, o.PeakNits)
		}
		r.Outputs = append(r.Outputs, o)
	}
	return r
}
