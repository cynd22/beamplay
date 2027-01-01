// Package probe runs only read-only queries. It never creates a surface.
package probe

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Output struct {
	Name                                      string
	Width, Height                             int
	NominalHz, Scale, ReferenceNits, PeakNits float64
	HDR, VRR                                  string
}
type Report struct {
	NightLightEnabled                                           string
	NightLightTemperature                                       int
	Outputs                                                     []Output
	PresentationVersion, PresentationClock, ColorManagerVersion string
	Errors                                                      []string
}

var ansi = regexp.MustCompile(`\x1b\[[0-9;]*m`)
var currentMode = regexp.MustCompile(`([0-9]+)x([0-9]+)@([0-9.]+)\*`)
var numeric = regexp.MustCompile(`[0-9]+(?:\.[0-9]+)?`)

func number(s string) float64 {
	m := numeric.FindString(s)
	v, _ := strconv.ParseFloat(m, 64)
	return v
}
func ParseOutputs(raw string) []Output {
	text := ansi.ReplaceAllString(raw, "")
	var out []Output
	for _, block := range strings.Split(text, "Output: ")[1:] {
		lines := strings.Split(block, "\n")
		parts := strings.Fields(lines[0])
		if len(parts) < 2 {
			continue
		}
		o := Output{Name: parts[1]}
		for _, line := range lines[1:] {
			s := strings.TrimSpace(line)
			switch {
			case strings.HasPrefix(s, "Modes:"):
				if m := currentMode.FindStringSubmatch(s); m != nil {
					o.Width, _ = strconv.Atoi(m[1])
					o.Height, _ = strconv.Atoi(m[2])
					o.NominalHz, _ = strconv.ParseFloat(m[3], 64)
				}
			case strings.HasPrefix(s, "Scale:"):
				o.Scale = number(strings.TrimPrefix(s, "Scale:"))
			case strings.HasPrefix(s, "HDR:"):
				o.HDR = strings.TrimSpace(strings.TrimPrefix(s, "HDR:"))
			case strings.HasPrefix(s, "Vrr:"):
				o.VRR = strings.TrimSpace(strings.TrimPrefix(s, "Vrr:"))
			case strings.HasPrefix(s, "SDR brightness:"):
				o.ReferenceNits = number(s)
			case strings.HasPrefix(s, "Peak brightness:"):
				if _, after, ok := strings.Cut(s, "overridden with:"); ok {
					o.PeakNits = number(after)
				} else {
					o.PeakNits = number(s)
				}
			}
		}
		out = append(out, o)
	}
	return out
}
func ReadOnly() Report {
	r := Report{}
	call := func(command string, args ...string) string {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, command, args...)
		// A helper may inherit stdout after the query process exits.
		cmd.WaitDelay = 100 * time.Millisecond
		b, e := cmd.Output()
		if e != nil {
			r.Errors = append(r.Errors, fmt.Sprintf("%s: %v", command, e))
			return ""
		}
		return string(b)
	}
	r.Outputs = ParseOutputs(call("kscreen-doctor", "-o"))
	w := call("wayland-info")
	for _, name := range []string{"wp_presentation", "wp_color_manager_v1"} {
		re := regexp.MustCompile(`interface: '` + name + `',\s+version:\s+([0-9]+)`)
		m := re.FindStringSubmatch(w)
		if len(m) > 1 {
			if name == "wp_presentation" {
				r.PresentationVersion = m[1]
			} else {
				r.ColorManagerVersion = m[1]
			}
		}
	}
	if strings.Contains(w, "presentation clock id: 1 (CLOCK_MONOTONIC)") {
		r.PresentationClock = "CLOCK_MONOTONIC"
	}
	enabled := strings.TrimSpace(call("busctl", "--user", "get-property", "org.kde.KWin", "/org/kde/KWin/NightLight", "org.kde.KWin.NightLight", "enabled"))
	if enabled == "b false" {
		r.NightLightEnabled = "false"
	} else if enabled == "b true" {
		r.NightLightEnabled = "true"
	}
	temperature := call("busctl", "--user", "get-property", "org.kde.KWin", "/org/kde/KWin/NightLight", "org.kde.KWin.NightLight", "currentTemperature")
	r.NightLightTemperature = int(number(temperature))
	return r
}
