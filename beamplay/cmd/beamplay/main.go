// beamplay provides headless verification and an on-screen HDR display path.
package main

import (
	"beamplay/internal/gpu"
	"beamplay/internal/media"
	"beamplay/internal/probe"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"runtime/pprof"
)

func main() {
	// BEAMPLAY_CPUPROFILE=path writes a Go CPU profile of the whole run
	// (time inside cgo calls is attributed to the calling Go function).
	stop := func() {}
	if path := os.Getenv("BEAMPLAY_CPUPROFILE"); path != "" {
		if f, err := os.Create(path); err == nil && pprof.StartCPUProfile(f) == nil {
			stop = func() { pprof.StopCPUProfile(); f.Close() }
		}
	}
	err := run(os.Args[1:])
	stop()
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	var code exitCode
	if errors.As(err, &code) {
		os.Exit(int(code)) // kms-send: the player's code (it printed its own lines)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "beamplay:", err)
		os.Exit(1)
	}
}

// usage is the top-level command list (each command's own flags: CMD -h).
const usage = "usage: beamplay version | monitors | report [--no-gpu] [--film FILE] [--out FILE] [LOG] | probe [--no-gpu | --json] | inspect [--json] FILE | config get|set|unset | tube FILE | list [play] [flags] | play [flags] FILE | pattern [flags] t1|t2|t4|t4m|decay | ab --a PRESET --b PRESET [flags] FILE | compare [flags] PRESET... FILE | kms-host | kms-send [--check] -- [play flags] FILE | kms-send --list [--restart] -- FILE"

func run(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("%s", usage)
	}
	switch args[0] {
	case "-h", "-help", "--help", "help":
		fmt.Println(usage)
		return nil
	case "version", "-version", "--version":
		fmt.Println("beamplay", versionText())
		return nil
	case "monitors":
		fmt.Println(probe.FormatConnectors(probe.Connectors()))
		return nil
	case "report":
		return reportCmd(args[1:], os.Stdout)
	case "probe":
		if len(args) == 2 && args[1] == "--json" {
			return writeProbeJSON(os.Stdout, probe.ForDirect())
		}
		noGPU := len(args) == 2 && args[1] == "--no-gpu"
		if len(args) != 1 && !noGPU {
			return fmt.Errorf("usage: beamplay probe [--no-gpu | --json]")
		}
		return runProbe(noGPU)
	case "inspect":
		return inspect(args[1:], os.Stdout, os.Stderr)
	case "config":
		return configCmd(args[1:], os.Stdout, os.Stderr)
	case "tube":
		return tube(args[1:])
	case "list":
		return listCommand(args[1:])
	case "play":
		return play(args[1:])
	case "pattern":
		return pattern(args[1:])
	case "ab":
		return ab(args[1:])
	case "compare":
		return compare(args[1:])
	case "kms-host":
		return kmsHost(args[1:])
	case "kms-send":
		return kmsSend(args[1:])
	default:
		return fmt.Errorf("unknown command %q; use version, monitors, report, probe, inspect, config, tube, list, play, pattern, ab, compare, kms-host or kms-send", args[0])
	}
}

// probeOutput is one output in `probe --json` (KScreen, read-only).
type probeOutput struct {
	Name          string  `json:"name"`
	Width         int     `json:"width"`
	Height        int     `json:"height"`
	NominalHz     float64 `json:"nominal_hz"`
	Scale         float64 `json:"scale"`
	HDR           string  `json:"hdr"`
	ReferenceNits float64 `json:"reference_nits"`
	PeakNits      float64 `json:"peak_nits"`
	VRR           string  `json:"vrr"`
}

// writeProbeJSON prints the read-only part of probe (KScreen outputs and the
// probe's warnings) as one JSON object for the UI's output picker. It never
// touches the GPU or opens a window.
func writeProbeJSON(w io.Writer, report probe.Report) error {
	out := struct {
		Outputs []probeOutput `json:"outputs"`
		Errors  []string      `json:"errors"`
	}{Outputs: []probeOutput{}, Errors: append([]string{}, report.Errors...)}
	for _, o := range report.Outputs {
		out.Outputs = append(out.Outputs, probeOutput{o.Name, o.Width, o.Height, o.NominalHz, o.Scale, o.HDR, o.ReferenceNits, o.PeakNits, o.VRR})
	}
	return json.NewEncoder(w).Encode(out)
}

func runProbe(noGPU bool) error {
	fmt.Println("probe\tvalue\tsource/status")
	fmt.Printf("FFmpeg\t%s\tin-process libavformat\n", media.Version())
	for _, lib := range []string{"libplacebo", "sdl3", "vulkan", "wayland-client"} {
		v, e := exec.Command("pkg-config", "--modversion", lib).Output()
		if e != nil {
			return e
		}
		fmt.Printf("%s\t%s", lib, v)
	}
	report := probe.ReadOnly()
	for _, o := range report.Outputs {
		fmt.Printf("Output + mode\t%s %dx%d %.6f Hz scale %.3f\tKScreen nominal\n", o.Name, o.Width, o.Height, o.NominalHz, o.Scale)
		fmt.Printf("HDR / R / P / VRR\t%s %.3f %.3f %s\tKScreen %s\n", o.HDR, o.ReferenceNits, o.PeakNits, o.VRR, o.Name)
	}
	fmt.Printf("Present feedback\twp_presentation v%s %s; colour manager v%s\tregistry only\n", report.PresentationVersion, report.PresentationClock, report.ColorManagerVersion)
	fmt.Printf("Night Light / colour temperature\t%s %dK\tKWin read-only properties\n", report.NightLightEnabled, report.NightLightTemperature)
	for _, e := range report.Errors {
		fmt.Printf("probe_warning\t%s\n", e)
	}
	if noGPU {
		fmt.Println("GPU / driver\tskipped\t--no-gpu")
	} else {
		runtime.LockOSThread()
		device, e := gpu.New()
		if e == nil {
			info := device.ProbeInfo()
			fmt.Printf("GPU / driver\t%s / %s / %s\theadless Vulkan\n", info.Name, info.DriverName, info.DriverInfo)
			fmt.Printf("Advertised present extensions\ttiming=%t id2=%t wait2=%t HDR=%t colorspace=%t\tphysical-device capabilities, no surface\n", info.PresentTiming, info.PresentID2, info.PresentWait2, info.HDRMetadata, info.SwapchainColorspace)
			device.Close()
		} else {
			fmt.Printf("probe_warning\t%s\n", e)
		}
		runtime.UnlockOSThread()
	}
	for _, p := range []string{"Actual refresh", "Surface colour spaces", "Fullscreen buffer = output pixels", "GPU frame time"} {
		fmt.Printf("%s\tunmeasured\tneeds device probe or human-only display launch\n", p)
	}
	fmt.Println("display_launch = false; no window, surface, or swapchain created")
	return nil
}
