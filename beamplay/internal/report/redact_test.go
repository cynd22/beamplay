package report

import (
	"path/filepath"
	"strings"
	"testing"
)

const sample = `# beamplay player log
# time: 2026-12-31 22:20:00 +0530
# file: /run/media/robin/Big Disk/My Secret Show/Secret Show - 01.mkv
# argv: ["/data/robin/src/beamplay", "play", "--control", "/run/user/1000/x.sock", "--look=/data/robin/mine.toml", "/run/media/robin/Big Disk/My Secret Show/Secret Show - 01.mkv"]
WARNING: radv is not a conformant Vulkan implementation, testing use only.
event=display_start output="DP-3" beam=false white_nits=230.000
event=look_settings path="/data/robin/src/presets/sd480.toml" crt_hz=0
event=tune_saved path="/data/robin/.config/beamplay/shaders/robins-look.toml" name="robins look" values={}
event=load seq=2 path="/mnt/b/Other Film (1999).mkv" start=0.000 source=24000/1001
event=subtitles source=embedded track=1 codec=ass title="Secret subs" reason="default" tracks=1 eng Secret subs; 2 jpn
event=audio_device driver="pipewire" device="Robin's Buds" rate=48000 channels=2
event=audio_failed path="/mnt/b/Other Film (1999).mkv" err="open /mnt/b/Other Film (1999).mkv: no such file"
event=plan source=24000/1001 crt_hz=95.999200 fph=5/2 reason=""
event=kms_feedback presents=12245 skipped_or_late=7
[matroska @ 0x1] Opening '/mnt/b/fonts/x.ttf' for reading
[mov @ 0x2] Other Film (1999) UDTA parsing failed
# ui: 14:41:33 beam off: missed present burst: beam disabled
    title           : Secret Show
{"event":"present","Path":"/mnt/b/Other Film (1999).mkv"}
event=load_failed seq=2 err="load: stat /media/Anne's Holiday.mkv: no such file or directory"
event=load_failed seq=3 err="load: stat /media/Series: Holiday Trip.mkv: no such file or directory"
event=load_failed seq=4 err="load: stat Holiday Trip.mkv: permission denied"
event=look_settings path="/data/robin/presets/MyName.toml" crt_hz=0
event=something_new note="Holiday Trip" where=/media/Holiday
event=beam_blocked reason="MEDIA ERROR: open /media/Holiday: input/output error"
event=beam_blocked reason="HARDWARE PRESENT TIMING UNAVAILABLE - RESTART PLAYER"
goroutine 1 [running]:
beamplay/internal/player.(*Model).Events(0xc000, {0x1, "Holiday Trip"})
	/data/robin/src/beamplay/internal/player/player.go:191 +0x1f
beamplay: open /data/robin/My Films/Third Film.mkv: no such file or directory
# exit: code 1
`

var robin = Options{Private: []string{"robin", "robins-pc"}, Shipped: func(n string) bool { return n == "sd480.toml" }}

func TestSharedLogNamesNoFilmPersonOrDevice(t *testing.T) {
	got := Redact(sample, robin)
	for _, private := range []string{"Secret", "Other Film", "Third Film", "My Films", "Big Disk", "robin", "Robin", "Buds", "/mnt", "/data", "/run", ".mkv", "x.ttf", "+0530", "Anne", "Holiday", "MyName", "/media", "/data"} {
		if strings.Contains(got, private) {
			t.Errorf("%q is in the shared log:\n%s", private, got)
		}
	}
}

func TestSharedLogKeepsWhatExplainsTheProblem(t *testing.T) {
	got := Redact(sample, robin)
	for _, useful := range []string{
		`output="DP-3"`, "sd480.toml", "source=24000/1001", "fph=5/2", "skipped_or_late=7", `driver="pipewire"`,
		"beam off: missed present burst", `err="load: stat <withheld>: no such file or directory"`, "permission denied", "input/output error",
		"HARDWARE PRESENT TIMING UNAVAILABLE", "internal/player/player.go:191", "player.(*Model).Events", "(FFmpeg, mov: 1 messages", "radv is not a conformant",
		"# flags: --control --look", "# exit: code 1", "1 timing records, 1 lines of unknown kind",
	} {
		if !strings.Contains(got, useful) {
			t.Errorf("%q is missing:\n%s", useful, got)
		}
	}
}

func TestLongLogKeepsItsStartAndEnd(t *testing.T) {
	log := "event=first\n" + strings.Repeat("event=slow_refresh total_ms=6\n", 5000) + "event=last\n"
	got := Redact(log, Options{})
	if n := strings.Count(got, "\n"); n > headLines+tailLines+3 {
		t.Fatalf("%d lines", n)
	}
	for _, want := range []string{"event=first", "event=last", "lines left out"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q", want)
		}
	}
}

func TestReportWithholdsBareNamesAndUntrustedMetadata(t *testing.T) {
	got := Redact(`event=load_failed seq=2 err="load: stat FamilySecret.abcdef: permission denied"
event=compare_skipped preset="FamilySecret"
event=subtitles lang="FamilySecret" title="My own subtitles"
event=audio_device device=FamilyBuds driver="pipewire"
event=gpu_priority requested=high granted=normal
event=kms_peak_bound requested=900.0 monitor=430.0
beamplay: display input: stat Family Holiday: no such file or directory
# exit: code 1 reason failed error FamilySecret at 12:34:56
`, Options{})
	got += Redact("beamplay: display requires measured/configured reference_nits, peak_nits and nominal_hz; use probe or explicit overrides", Options{})
	if strings.Contains(got, "Family") {
		t.Errorf("private names in report:\n%s", got)
	}
	for _, want := range []string{"no such file or directory", "permission denied", "reference_nits", "requested=high", "requested=900.0"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
}

func TestOnlyBundledLooksCanBeNamed(t *testing.T) {
	got := Redact(`event=look_settings path="/app/presets/New Family Look.toml"
event=look_settings path="/app/presets/sd480.toml"`, Options{Shipped: func(string) bool { return true }})
	if strings.Contains(got, "Family") || !strings.Contains(got, "sd480.toml") {
		t.Fatal(got)
	}
}

func TestBundledLookNames(t *testing.T) {
	count := 0
	for _, pattern := range []string{"*.toml", "*/*.toml"} {
		files, err := filepath.Glob(filepath.Join("../../presets", pattern))
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			name := filepath.Base(file)
			if name == "suggested.toml" {
				continue
			}
			count++
			if !bundledLooks[name] {
				t.Errorf("unlisted preset %s", name)
			}
		}
	}
	if count != len(bundledLooks) {
		t.Fatalf("%d presets, %d public names", count, len(bundledLooks))
	}
}

func TestFilenameLinesAreNotNewLogEntries(t *testing.T) {
	for _, log := range []string{
		"event=plan source=24\nbeamplay: display input: stat Film\nevent=custom label=PrivateName\n[PrivatePlayer @ x]\nTail.mkv: no such file or directory\n# exit: code 1",
		"# beamplay player log\n# time: 2026-12-31 22:20:00 +0530\n# file: /films/Film\nevent=custom label=PrivateName\nTail.mkv\n# argv: [\"play\"]\nevent=plan source=24",
	} {
		got := Redact(log, Options{})
		if strings.Contains(got, "Private") || !strings.Contains(got, "source=24") {
			t.Error(got)
		}
	}
}

func TestReportKeepsStatusAndBrightnessDiagnostics(t *testing.T) {
	got := Redact(`event=gpu_priority requested=realtime device=ready
event=kms_send_peak_bound requested=800.0 desktop=400.0
# ui: 12:00:00 beam off: missed present burst: beam disabled (after a transition)
`, Options{})
	for _, want := range []string{"device=ready", "requested=800.0", "missed present burst"} {
		if !strings.Contains(got, want) {
			t.Errorf("lost %s in %s", want, got)
		}
	}
}

func TestAmbiguousLibraryHeaderWithholdsLog(t *testing.T) {
	got := Redact(`# beamplay player log
# time: 2026-12-31 22:20:00 +0530
# file: /films/title
# argv: ["--private"]
event=custom label=PrivateName
Tail.mkv
# argv: ["play"]`, Options{})
	if strings.Contains(strings.ToLower(got), "private") {
		t.Error(got)
	}
}
