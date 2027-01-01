// Package report turns a player log into something that can be posted in
// public: what the player did, without what was being watched or by whom.
//
// A log is private by nature. It names the film in its header, in events, in
// error texts and in messages from FFmpeg. Redact therefore does not look for
// private things to remove. It rebuilds each line from the parts it knows to
// be safe and leaves the rest out; a line of an unknown kind is only counted.
// As a second net, every path and file name the log states is withheld
// wherever it still appears.
package report

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Lines kept from the start and the end of a long log.
const headLines, tailLines = 120, 200

const withheld = "<withheld>"

// Only public names are printable. The installed presets folder can also
// contain files the viewer added. TestBundledLookNames checks this list.
var bundledLooks = set(strings.Fields(`
1-fixed.toml 1-living-room-kv.toml 2-season-binge.toml 2-spot-soft.toml 3-showroom-cranked.toml
3-spot-sharp.toml 4-h-035.toml 5-h-060.toml 6-tv.toml 7-tv-bright.toml arcade-240.toml
beam-only.toml coarse.toml color-p22.toml color-trinitron.toml comfort-hd.toml comfort-sd.toml
current-soft.toml current.toml everything-nohalo.toml everything.toml fine-soft.toml fine.toml
glass-diffuse-halo.toml glass-diffuse.toml glass-halo-wide.toml glass-halo.toml
hd-everything-nohalo.toml hd-everything.toml hd-plain.toml hd.toml late-night.toml
mask-dot.toml mask-rgb-cut.toml mask-rgb.toml mask-slot.toml off.toml pal-100hz.toml
pal576.toml pvm-studio.toml sd480-qd-oled.toml sd480.toml trinitron-all-gain07.toml
trinitron-all-nohalo.toml trinitron-all.toml trinitron-tv.toml wega-hd.toml wega480.toml
wega576.toml
`)...)

var (
	field = regexp.MustCompile(`([a-z_A-Z]+)=("(?:[^"\\]|\\.)*"|\S*)`)
	// Quoted values that are the program's or the system's own words.
	safeText = set("reason", "beam_reason", "output", "model", "driver", "mode", "color", "pq_mapping", "mask_type",
		"fph", "replan", "status", "phase", "scene", "signal", "differing", "pattern")
	privateText = set("device", "name", "title", "preset", "wanted", "lang", "stream")
	errorText   = set("err", "error", "failure", "attachments_error", "live_feed_error")
	pathKeys    = set("path", "file", "requested", "out", "look", "log", "sidecar")
	plain       = regexp.MustCompile(`^[\w.,:+%@()<>\[\]{}-]*$`)
	ratio       = regexp.MustCompile(`^-?\d+/\d+$`)
	// What a file name or a path looks like inside a sentence.
	nameLike  = regexp.MustCompile("[/~\\\\'\"`]|\\.[A-Za-z][A-Za-z0-9]{1,4}\\b")
	operation = regexp.MustCompile(`^(?:(?:beamplay|load|look|stat|open|read|play|config|audio|display input|subtitles|kms|inspect|media|lstat)\b:? ?)+`)
	argvFlag  = regexp.MustCompile(`"(--?[a-z][a-z-]*)(?:=[^"]*)?"`)
	logTime   = regexp.MustCompile(`^# time: \d{4}-\d\d-\d\d \d\d:\d\d:\d\d( [+-]\d{4})?$`)
	exitCode  = regexp.MustCompile(`^# exit: code -?\d+\b`)
	digits    = regexp.MustCompile(`^\d+$`)
	nits      = regexp.MustCompile(`^\d+\.\d$`)
	decimal   = regexp.MustCompile(`\d+\.\d+(e[+-]?\d+)?`)
	uiNote    = regexp.MustCompile(`^(# ui: \d\d:\d\d:\d\d )(.*)$`)
	library   = regexp.MustCompile(`^\[([\w,]+) @ `)
	frameFunc = regexp.MustCompile(`^((?:beamplay|main|runtime|sync|syscall|os|net|encoding)[\w./*()\[\]]*\.[\w.()*\[\]]+)\(`)
	frameFile = regexp.MustCompile(`^\s+\S*?/((?:internal|cmd)/[\w./]+\.go:\d+)`)
	goroutine = regexp.MustCompile(`^goroutine \d+ \[[\w ,]+\]:?$`)
)

// Causes worth keeping from an error that also names a file.
var causes = []string{"no such file or directory", "permission denied", "is a directory", "input/output error",
	"no space left on device", "Invalid data found when processing input", "End of file", "timed out", "deadline exceeded",
	"device lost", "connection refused", "TUBE LINES EXCEED SOURCE HEIGHT", "no video", "not supported", "unsupported"}

func set(names ...string) map[string]bool {
	m := map[string]bool{}
	for _, n := range names {
		m[n] = true
	}
	return m
}

// Options say what Redact may show and must hide beyond its own rules.
type Options struct {
	// Private words are withheld wherever they appear: login and host name.
	Private []string
	// Shipped reports whether a preset file name comes with the program. Any
	// other look is the user's, and its name theirs.
	Shipped func(name string) bool
}

// Redact returns the shareable part of a player log.
func Redact(log string, o Options) string {
	lines := strings.Split(strings.TrimRight(log, "\n"), "\n")
	// A Linux file name can span lines. The library writes the raw path
	// between its time and JSON argv. Never parse pieces of it as events.
	if len(lines) > 3 && lines[0] == "# beamplay player log" && strings.HasPrefix(lines[2], "# file: ") {
		if strings.Count(log, "\n# argv: [") != 1 {
			return "(ambiguous player log header, log left out)\n"
		}
		i := 3
		for i < len(lines) && !strings.HasPrefix(lines[i], "# argv: [") {
			i++
		}
		if i > 3 {
			lines[2] = strings.Join(lines[2:i], "\n")
			lines = append(lines[:3], lines[i:]...)
		}
	}
	// main prints its final error just before exit. It too can contain
	// unquoted newlines. Only the library's exit summary can follow it.
	for i, l := range lines {
		if strings.HasPrefix(l, "beamplay:") {
			end := len(lines)
			if exitCode.MatchString(lines[end-1]) {
				end--
			}
			lines[i] = strings.Join(lines[i:end], "\n")
			lines = append(lines[:i+1], lines[end:]...)
			break
		}
	}
	names := namesIn(lines)
	for _, p := range o.Private {
		if len(p) >= 3 {
			names = append(names, p)
		}
	}
	// Longest first, or a folder's name would break up the path holding it.
	sort.Slice(names, func(i, j int) bool { return len(names[i]) > len(names[j]) })

	var kept []string
	records, unknown := 0, 0
	fromLibrary := map[string]int{}
	for _, l := range lines {
		if strings.TrimSpace(l) == "" {
			continue
		}
		if strings.HasPrefix(l, "{") {
			records++
			continue
		}
		if m := library.FindStringSubmatch(l); m != nil {
			fromLibrary[m[1]+causeIn(l)]++
			continue
		}
		out, ok := rebuild(l, o)
		if !ok {
			unknown++
			continue
		}
		for _, n := range names {
			if strings.HasPrefix(out, "# flags:") {
				break // our own words; a film called "list" must not hide them
			}
			out = strings.ReplaceAll(out, n, withheld)
		}
		kept = append(kept, out)
	}
	if n := len(kept) - headLines - tailLines; n > 0 {
		kept = append(append(append([]string{}, kept[:headLines]...), fmt.Sprintf("... %d lines left out ...", n)), kept[len(kept)-tailLines:]...)
	}
	for _, name := range sortedKeys(fromLibrary) {
		kept = append(kept, fmt.Sprintf("(FFmpeg, %s: %d messages, texts left out)", name, fromLibrary[name]))
	}
	if records+unknown > 0 {
		kept = append(kept, fmt.Sprintf("(left out: %d timing records, %d lines of unknown kind)", records, unknown))
	}
	return strings.Join(kept, "\n") + "\n"
}

// rebuild returns the safe parts of a line, or false for a kind it does not know.
func rebuild(l string, o Options) (string, bool) {
	switch {
	case strings.HasPrefix(l, "event="):
		return rebuildEvent(l, o), true
	case logTime.MatchString(l):
		// Without the zone: it tells roughly where someone lives.
		return l[:len("# time: 2006-01-02 15:04:05")], true
	case strings.HasPrefix(l, "# file:"):
		return "# file: " + withheld, true
	case strings.HasPrefix(l, "# argv:"):
		var flags []string
		for _, m := range argvFlag.FindAllStringSubmatch(l, -1) {
			flags = append(flags, m[1])
		}
		return "# flags: " + strings.Join(flags, " "), true
	case l == "# beamplay player log":
		return l, true
	case exitCode.MatchString(l):
		// The rest can repeat the last stderr line verbatim.
		return exitCode.FindString(l) + causeIn(l), true
	case strings.HasPrefix(l, "beamplay:"), strings.HasPrefix(l, "WARNING:"),
		strings.HasPrefix(l, "panic:"), strings.HasPrefix(l, "fatal error:"):
		return sentence(l), true
	case goroutine.MatchString(l):
		return l, true
	}
	if m := uiNote.FindStringSubmatch(l); m != nil {
		return m[1] + sentence(m[2]), true
	}
	if m := frameFile.FindStringSubmatch(l); m != nil {
		return "  " + m[1], true
	}
	if m := frameFunc.FindStringSubmatch(l); m != nil {
		return m[1], true
	}
	return "", false
}

func rebuildEvent(l string, o Options) string {
	// The track list is free text to the end of the line.
	l, _, _ = strings.Cut(l, " tracks=")
	var b strings.Builder
	for i, m := range field.FindAllStringSubmatch(l, -1) {
		key, v := m[1], m[2]
		text, isText := unquote(v)
		switch {
		case v == "" || text == "" || text == "none":
		case key == "device" && strings.HasPrefix(l, "event=gpu_priority ") && (v == "ready" || v == "failed"):
		case privateText[key] && (isText || key != "stream" || !digits.MatchString(v)):
			v = withheld
		case key == "requested" && strings.HasPrefix(l, "event=gpu_priority ") && (v == "high" || v == "realtime" || v == "default"):
		case key == "requested" && nits.MatchString(v) && (strings.HasPrefix(l, "event=kms_peak_bound ") ||
			strings.HasPrefix(l, "event=kms_send_peak_bound ") || strings.HasPrefix(l, "event=kms_reference_bound ")):
		case pathKeys[key] && v != "true" && v != "false":
			name := filepath.Base(text)
			if v = withheld; key == "path" && bundledLooks[name] && o.Shipped != nil && strings.Contains(text, "/presets/") && o.Shipped(name) {
				v = name
			}
		case errorText[key]:
			v = `"` + sentence(text) + `"`
		case isText && safeText[key]:
			if nameLike.MatchString(text) || strings.HasPrefix(text, "MEDIA ERROR") {
				v = `"` + sentence(text) + `"`
			}
		case !isText && (plain.MatchString(v) && !nameLike.MatchString(numberless(v)) || ratio.MatchString(v)):
		default:
			v = withheld
		}
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(key + "=" + v)
	}
	return b.String()
}

// numberless drops decimals, whose point would look like a file's extension.
func numberless(v string) string {
	return decimal.ReplaceAllString(v, "")
}

// Even a plain word with no slash or extension can be a file name.
// Keep fixed diagnostics intact and reconstruct all other errors.
var diagnostics = set(
	"beamplay: display requires measured/configured reference_nits, peak_nits and nominal_hz; use probe or explicit overrides",
	"beamplay: display requires an explicit --output or config output; `beamplay monitors` lists the names",
	"WARNING: radv is not a conformant Vulkan implementation, testing use only.",
	"beam off: missed present burst: beam disabled",
	"beam off: missed present burst: beam disabled (after a transition)",
	"beam restored after a transition",
)

func sentence(s string) string {
	if diagnostics[s] {
		return s
	}
	return strings.TrimSpace(strings.TrimSpace(operation.FindString(s))+" "+withheld) + causeIn(s)
}

func causeIn(s string) string {
	for _, c := range causes {
		if strings.Contains(s, c) {
			return ": " + c
		}
	}
	return ""
}

func unquote(v string) (string, bool) {
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		return v[1 : len(v)-1], true
	}
	return v, false
}

// namesIn collects every path the log states, its file name and the name
// without its extension, to withhold them in other lines too.
func namesIn(lines []string) []string {
	seen := map[string]int{}
	add := func(p string) {
		base := filepath.Base(p)
		for _, n := range []string{p, base, strings.TrimSuffix(base, filepath.Ext(base))} {
			if len(n) >= 4 && strings.Contains(p, "/") && !strings.Contains(p, "/presets/") {
				seen[n]++
			}
		}
	}
	for _, l := range lines {
		if p, ok := strings.CutPrefix(l, "# file: "); ok {
			add(p)
		}
		if strings.HasPrefix(l, "event=") {
			for _, m := range field.FindAllStringSubmatch(l, -1) {
				if text, _ := unquote(m[2]); pathKeys[m[1]] {
					add(text)
				}
			}
		}
	}
	return sortedKeys(seen)
}

func sortedKeys(m map[string]int) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
