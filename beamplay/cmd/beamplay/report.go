package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"time"

	"beamplay/internal/gpu"
	"beamplay/internal/media"
	"beamplay/internal/probe"
	"beamplay/internal/report"
)

const reportUsage = "usage: beamplay report [--no-gpu] [--film FILE] [--out FILE] [LOG]"

// releaseVersion is the newest release this source belongs to. CHANGELOG.md and
// nix/package.nix carry the same number; TestReleaseVersionAgrees checks them.
const releaseVersion = "0.1.1"

// versionText names the build: the release, the git commit Go recorded, and
// whether files were changed after it. A source archive has only the release.
func versionText() string {
	v := map[string]string{}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			v[s.Key] = s.Value
		}
	}
	return versionFrom(v)
}

func versionFrom(v map[string]string) string {
	rev := v["vcs.revision"]
	if rev == "" {
		return releaseVersion + ", built without git (source archive)"
	}
	text := releaseVersion + ", commit " + rev[:min(12, len(rev))]
	if day, _, ok := strings.Cut(v["vcs.time"], "T"); ok {
		text += " of " + day
	}
	if v["vcs.modified"] == "true" {
		text += ", with local changes"
	}
	return text
}

// reportCmd writes what a problem report needs: the system, the monitors and
// the newest player log (or LOG) with names withheld (internal/report). With
// --film it adds the film's format, without its name, titles or folder.
func reportCmd(args []string, stdout io.Writer) error {
	noGPU, out, log, film := false, "", "", ""
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--no-gpu":
			noGPU = true
		case a == "--out" && i+1 < len(args):
			i++
			out = args[i]
		case a == "--film" && i+1 < len(args):
			i++
			film = args[i]
		case strings.HasPrefix(a, "-") && a != "-" || log != "":
			return fmt.Errorf("%s", reportUsage)
		default:
			log = a
		}
	}
	if log == "" {
		log = newestLog(logPatterns()...)
	}
	var b strings.Builder
	b.WriteString("beamplay problem report\nRead it through before you post it: names of films, folders, devices and people\nare replaced by <withheld>, but no filter is perfect.\n\n")
	writeSystem(&b, noGPU)
	if film != "" {
		writeFilm(&b, film)
	}
	b.WriteString("\nPlayer log\n")
	if log == "" {
		b.WriteString("  none found: play something first, or run `beamplay report LOG`\n")
	} else {
		data, err := os.ReadFile(log)
		if err != nil {
			return err
		}
		if s, err := os.Stat(log); err == nil {
			fmt.Fprintf(&b, "  from %s, last written %s (%s ago). Is that the run with the problem?\n", logKind(log), s.ModTime().Format("2006-01-02 15:04"), age(time.Since(s.ModTime())))
		}
		b.WriteString(report.Redact(string(data), report.Options{Private: privateWords(), Shipped: shippedLook}))
	}
	if out == "" {
		_, err := io.WriteString(stdout, b.String())
		return err
	}
	return os.WriteFile(out, []byte(b.String()), 0o600)
}

func writeSystem(w io.Writer, noGPU bool) {
	line := func(k, v string) {
		if v = strings.TrimSpace(v); v == "" {
			v = "unknown"
		}
		fmt.Fprintf(w, "%-12s %s\n", k, v)
	}
	line("beamplay", versionText())
	line("FFmpeg", media.Version())
	line("libplacebo", firstLine("pkg-config", "--modversion", "libplacebo"))
	line("system", osName("/etc/os-release"))
	kernel, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	line("kernel", string(kernel))
	cpuinfo, _ := os.ReadFile("/proc/cpuinfo")
	line("CPU", cpuText(string(cpuinfo)))
	meminfo, _ := os.ReadFile("/proc/meminfo")
	line("memory", memoryText(string(meminfo)))
	load, _ := os.ReadFile("/proc/loadavg")
	line("busy", loadText(string(load), runtime.NumCPU()))
	line("desktop", os.Getenv("XDG_CURRENT_DESKTOP")+" "+os.Getenv("XDG_SESSION_TYPE"))
	line("KWin", firstLine("kwin_wayland", "--version"))
	if noGPU {
		line("GPU", "not asked, because a film was playing")
	} else {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if device, err := gpu.New(); err != nil {
			line("GPU", err.Error())
		} else {
			info := device.ProbeInfo()
			device.Close()
			line("GPU", info.Name+" / "+info.DriverName+" / "+info.DriverInfo)
		}
	}
	fmt.Fprintf(w, "\nMonitors (kernel)\n%s\n", probe.FormatConnectors(probe.Connectors()))
	if outputs := probe.ReadOnly().Outputs; len(outputs) > 0 {
		fmt.Fprintln(w, "Monitors (desktop)")
		for _, o := range outputs {
			fmt.Fprintf(w, "  %-10s %dx%d at %.3f Hz, scale %.2f, HDR %s, VRR %s, SDR white %.0f, peak %.0f nits\n", o.Name, o.Width, o.Height, o.NominalHz, o.Scale, o.HDR, o.VRR, o.ReferenceNits, o.PeakNits)
		}
	}
}

// writeFilm describes a film by its format alone.
func writeFilm(w io.Writer, path string) {
	f, err := inspectFile(path, "")
	if err != nil {
		fmt.Fprintf(w, "\nFilm\n  could not be read\n")
		return
	}
	fmt.Fprintf(w, "\nFilm\n  %d x %d, %s, %s frames per second, variable %t, fields %s\n  primaries %s, transfer %s, matrix %s, range %s\n", f.Width, f.Height, f.Codec, f.FrameRate, f.VFR, f.FieldOrder, f.Color.Primaries, f.Color.Transfer, f.Color.Matrix, f.Color.Range)
	for _, a := range f.AudioTracks {
		fmt.Fprintf(w, "  audio %d: %s, %d channels\n", a.Index, a.Codec, a.Channels)
	}
	for _, s := range f.SubtitleTracks {
		fmt.Fprintf(w, "  subtitles %d: %s, picture %t, forced %t\n", s.Index, s.Codec, s.Bitmap, s.Forced)
	}
	fmt.Fprintf(w, "  subtitle file beside it: %t\n", f.SidecarSubtitle != nil)
}

func age(d time.Duration) string {
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%d minutes", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d hours", int(d.Hours()))
	}
	return fmt.Sprintf("%d days", int(d.Hours()/24))
}

func logKind(path string) string {
	switch name := filepath.Base(path); {
	case strings.HasPrefix(name, "player-"):
		return "the library"
	case strings.HasPrefix(name, "kms-list"):
		return "kms-list"
	case strings.HasPrefix(name, "kms-"):
		return "kms-play"
	}
	return "the file you gave"
}

// shippedLook reports whether name is a preset that comes with the program.
func shippedLook(name string) bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	root := filepath.Join(filepath.Dir(exe), "presets")
	for _, pattern := range []string{"*.toml", "*/*.toml"} {
		found, _ := filepath.Glob(filepath.Join(root, pattern))
		for _, f := range found {
			if filepath.Base(f) == name {
				return true
			}
		}
	}
	return false
}

// procValue is the first "key : value" of a /proc file.
func procValue(text, key string) string {
	for _, l := range strings.Split(text, "\n") {
		if k, v, ok := strings.Cut(l, ":"); ok && strings.TrimSpace(k) == key {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func cpuText(cpuinfo string) string {
	name := procValue(cpuinfo, "model name")
	if name == "" {
		name = runtime.GOARCH
	}
	return fmt.Sprintf("%s, %d threads", name, runtime.NumCPU())
}

func memoryText(meminfo string) string {
	gib := func(key string) float64 {
		var kb float64
		fmt.Sscan(procValue(meminfo, key), &kb)
		return kb / (1 << 20)
	}
	if gib("MemTotal") == 0 {
		return ""
	}
	return fmt.Sprintf("%.0f GiB, %.0f GiB of it free to use now", gib("MemTotal"), gib("MemAvailable"))
}

// loadText says how busy the processor has been: programs wanting to run, on
// average, over the last 1, 5 and 15 minutes.
func loadText(loadavg string, threads int) string {
	f := strings.Fields(loadavg)
	if len(f) < 3 {
		return ""
	}
	return fmt.Sprintf("%s, %s, %s programs wanting to run (1, 5, 15 minutes), for %d threads", f[0], f[1], f[2], threads)
}

func firstLine(command string, args ...string) string {
	out, err := exec.Command(command, args...).Output()
	if err != nil {
		return ""
	}
	l, _, _ := strings.Cut(string(out), "\n")
	return l
}

func osName(path string) string {
	data, _ := os.ReadFile(path)
	for _, l := range strings.Split(string(data), "\n") {
		if v, ok := strings.CutPrefix(l, "PRETTY_NAME="); ok {
			return strings.Trim(v, `"'`)
		}
	}
	return ""
}

func privateWords() []string {
	var out []string
	if u, err := user.Current(); err == nil {
		out = append(out, u.Username)
		if name := strings.Trim(u.Name, ", "); name != "" {
			out = append(out, name)
		}
	}
	if h, err := os.Hostname(); err == nil {
		out = append(out, h)
	}
	return out
}

// logPatterns: the library's player logs, then those of kms-play and kms-list,
// which write beside the program.
func logPatterns() []string {
	state := os.Getenv("XDG_STATE_HOME")
	if state == "" {
		if home, err := os.UserHomeDir(); err == nil {
			state = filepath.Join(home, ".local", "state")
		}
	}
	logs := filepath.Join(state, "beamplay", "logs")
	// An installed copy cannot write beside itself: its kms logs are there too.
	p := []string{filepath.Join(logs, "player-*.log"), filepath.Join(logs, "kms-*.stderr")}
	if exe, err := os.Executable(); err == nil {
		p = append(p, filepath.Join(filepath.Dir(exe), "logs", "kms-*.stderr"))
	}
	return p
}

func newestLog(patterns ...string) string {
	type entry struct {
		path string
		at   int64
	}
	var all []entry
	for _, p := range patterns {
		found, _ := filepath.Glob(p)
		for _, f := range found {
			if s, err := os.Stat(f); err == nil {
				all = append(all, entry{f, s.ModTime().UnixNano()})
			}
		}
	}
	if len(all) == 0 {
		return ""
	}
	sort.Slice(all, func(i, j int) bool { return all[i].at > all[j].at })
	return all[0].path
}
