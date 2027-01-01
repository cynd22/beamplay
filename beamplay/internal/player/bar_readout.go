package player

import (
	"fmt"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"beamplay/internal/media"
	"beamplay/internal/panel"
	"beamplay/internal/player/control"
	"beamplay/internal/playlist"
	"beamplay/internal/subs"
	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
)

// PlaybackBarOptions enables the player-drawn bar for one playback session.
type PlaybackBarOptions struct {
	Direct bool
}

func barTime(seconds float64) string {
	n := int(max(0, seconds))
	if n >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", n/3600, n/60%60, n%60)
	}
	return fmt.Sprintf("%d:%02d", n/60, n%60)
}
func chapterAt(ch []media.Chapter, pos float64) string {
	for i := len(ch) - 1; i >= 0; i-- {
		if pos >= ch[i].Start && (ch[i].End <= ch[i].Start || pos < ch[i].End) {
			return ch[i].Title
		}
	}
	return ""
}
func fileTitle(path string) string {
	if path == "" {
		return "Loading…"
	}
	name := filepath.Base(path)
	return strings.TrimSuffix(name, filepath.Ext(name))
}
func shaderTitle(path string) string {
	switch fileTitle(path) {
	case "sd480":
		return "SD 480"
	case "pal576":
		return "PAL 576"
	case "wega480":
		return "WEGA 480"
	case "wega576":
		return "WEGA 576"
	}
	if path == "" {
		return "My config"
	}
	return fileTitle(path)
}

type barTrack struct {
	lang, name string
	index      int
}

func languageName(code string) string {
	if code == "" || code == "und" {
		return "Unknown"
	}
	tag, err := language.Parse(code)
	if err != nil {
		return code
	}
	return display.English.Tags().Name(tag)
}
func trackText(tracks []barTrack, selected int) (string, string) {
	for i, t := range tracks {
		if t.index != selected {
			continue
		}
		lang := languageName(t.lang)
		short := lang
		full := lang
		if t.name != "" {
			full += " · " + t.name
		}
		for j, other := range tracks {
			if i != j && languageName(other.lang) == lang {
				short = full
				break
			}
		}
		if len(tracks) > 1 {
			n := fmt.Sprintf(" %d/%d", i+1, len(tracks))
			short += n
			full += n
		}
		return short, full
	}
	return "Off", "Off"
}
func availableTracks(t *MediaTracks) (audio, sub []barTrack) {
	if t == nil {
		return
	}
	for _, a := range t.Audio {
		audio = append(audio, barTrack{a.Language, a.Title, a.Index})
	}
	for _, s := range t.Subtitles {
		if subs.Switchable(s) == nil {
			sub = append(sub, barTrack{s.Language, s.Title, s.Index})
		}
	}
	if t.SidecarSubtitle != "" {
		sub = append(sub, barTrack{"", fileTitle(t.SidecarSubtitle), subs.SidecarTrack})
	}
	return
}

func ratio(s string) float64 {
	n, d, _ := strings.Cut(s, "/")
	a, _ := strconv.ParseFloat(n, 64)
	if d != "" {
		b, _ := strconv.ParseFloat(d, 64)
		if b <= 0 {
			return 0
		}
		a /= b
	}
	return a
}
func decimals(n float64, digits int) string {
	return strings.TrimRight(strings.TrimRight(strconv.FormatFloat(n, 'f', digits, 64), "0"), ".")
}

// A common film or TV rate and the usual 96/100/120 Hz tube do not need
// their fractions repeated. Compare ratios numerically so 2 and 2/1 agree.
func unusualTiming(source, fph string, panelHz float64) (bool, bool) {
	hz := ratio(source)
	for _, standard := range []struct{ source, tube float64 }{{24000.0 / 1001, 96}, {24, 96}, {25, 100}, {30000.0 / 1001, 120}, {30, 120}, {50, 100}, {60000.0 / 1001, 120}, {60, 120}} {
		if math.Abs(hz-standard.source) < .0001 {
			return false, fph != "" && math.Abs(ratio(fph)-panelHz/standard.tube) > .012
		}
	}
	return source != "", fph != ""
}

func (b *playbackUI) entries(m *Model) ([]playlist.Entry, int) {
	if b.playlist != nil {
		s := b.playlist.Snapshot()
		s.Entries[s.Current].Position = s.Position
		return s.Entries, s.Current
	}
	e := playlist.Entry{Progress: playlist.Progress{Position: m.seekPosition(), Watched: strings.HasPrefix(m.Message, "END OF FILE")}}
	if s := b.owner.looks.src; s != nil {
		e.Path = s.MediaFile()
		e.Duration = s.MediaDuration()
	}
	return []playlist.Entry{e}, 0
}

func (b *playbackUI) readout(m *Model, now time.Time, info bool) (panel.BarReadout, []control.Detail) {
	l := b.owner.looks
	env := controlEnv{}
	l.fill(&env)
	snapshot := m.state()
	st := m.controlStatus(&snapshot, &env, now)
	var path string
	if l.src != nil {
		path = l.src.MediaFile()
	}
	pos := m.seekPosition()
	remain := max(0, st.Duration-pos)
	speed := 1.
	if env.plan != nil && env.plan.Speed > 0 {
		speed = env.plan.Speed
	}
	ends := now.Add(time.Duration(remain / speed * float64(time.Second))).Format("15:04")
	v := panel.BarReadout{Title: fileTitle(path), Shader: b.lookTitle(st.Look), Elapsed: barTime(pos), Total: barTime(st.Duration), VolumePercent: int(math.Round(100 * st.Volume)), Muted: st.Muted, Paused: st.Paused || st.EOF, Misses: st.Misses, BeamOff: st.BeamReason, Tune: b.tuning, Timing: "—"}
	if st.Duration > 0 {
		v.Position = min(1, max(0, pos/st.Duration))
	}
	switch b.clockMode {
	case 1:
		v.Total = "−" + barTime(remain)
	case 2:
		v.Total = ends
	}
	if b.playlist != nil {
		idx, count := b.playlist.indexAndCount()
		if count > 1 {
			v.Playlist = fmt.Sprintf("%d/%d", idx+1, count)
		}
	}
	var mt *MediaTracks
	if l.tracks != nil {
		mt = l.tracks.MediaTracks()
	}
	lines := m.lookConfig().TubeLines
	if lines == 0 && mt != nil {
		lines = mt.Video.Height
	}
	if st.SourceRate != "" {
		v.Timing = fmt.Sprintf("%s fps → %.0f Hz", decimals(ratio(st.SourceRate), 3), st.CRTHz)
		if lines > 0 {
			v.Timing += fmt.Sprintf(" · %dp", lines)
		}
	}
	if a, c := unusualTiming(st.SourceRate, st.FPH, st.PanelHz); a || c {
		if a {
			v.Fraction = st.SourceRate
		}
		if c {
			v.Sweeps = st.FPH + " fph"
		}
	}
	if ms := int(math.Round(st.AudioOffset * 1000)); ms != 0 {
		v.Offset = fmt.Sprintf("%+d ms", ms)
		v.OffsetChanged = now.Before(b.offsetUntil)
	}
	if st.AudioOffset != b.lastOffset {
		b.lastOffset = st.AudioOffset
		b.offsetUntil = now.Add(2 * time.Second)
		v.OffsetChanged = true
	}
	if st.Source.Deband {
		v.Fixes = "db"
		if st.Source.DebandError != "" {
			v.Fixes = "db!"
			v.FixProblem = true
		}
	}
	if st.Source.Deflicker > 0 {
		v.Fixes = strings.TrimSpace(v.Fixes + " df")
	}
	if math.Abs(speed-1) > .000001 {
		v.Speed = decimals(speed, 4) + "×"
	}
	if st.Decode != "software" {
		v.Decoder = st.Decode
	}
	audio, sub := availableTracks(mt)
	v.Audio, v.AudioDetail = trackText(audio, int(st.AudioTrack))
	v.Subtitles, v.SubtitleDetail = trackText(sub, int(st.SubTrack))
	if mt != nil {
		v.Chapter = chapterAt(mt.Chapters, pos)
		if st.Duration > 0 {
			for _, ch := range mt.Chapters {
				v.Chapters = append(v.Chapters, ch.Start/st.Duration)
			}
		}
	}
	if !info {
		return v, nil
	}
	return v, m.details(&env, now)
}

// details lists everything the details page shows: timing first, then the
// file. Both the player's own page and the library's overlay use it.
func (m *Model) details(env *controlEnv, now time.Time) []control.Detail {
	s := m.state()
	st := m.controlStatus(&s, env, now)
	var mt *MediaTracks
	if env.tracks != nil {
		mt = env.tracks.MediaTracks()
	}
	meta, lines, layout := media.Metadata{}, m.lookConfig().TubeLines, ""
	audio, sub := availableTracks(mt)
	_, audioName := trackText(audio, int(st.AudioTrack))
	_, subName := trackText(sub, int(st.SubTrack))
	if mt != nil {
		meta = mt.Video
		for _, a := range mt.Audio {
			if a.Index == int(st.AudioTrack) {
				layout = a.Layout
				break
			}
		}
	}
	if lines == 0 {
		lines = meta.Height
	}
	speed := 1.
	if env.plan != nil && env.plan.Speed > 0 {
		speed = env.plan.Speed
	}
	picture := ""
	if meta.Width > 0 {
		picture = fmt.Sprintf("%d × %d", meta.Width, meta.Height)
		if lines > 0 {
			picture += fmt.Sprintf(" · drawn with %d tube lines", lines)
		}
	}
	format := meta.Codec
	if meta.BitDepth > 0 {
		format += fmt.Sprintf(" · %d bits", meta.BitDepth)
	}
	switch meta.Color.Transfer {
	case "smpte2084":
		format += " · HDR, PQ"
	case "arib-std-b67":
		format += " · HDR, HLG"
	case "", "unknown", "unspecified":
	default:
		format += " · SDR, " + meta.Color.Transfer
	}
	decoder := st.Decode
	if meta.DecodeReason != "" {
		decoder += " · " + meta.DecodeReason
	}
	rate := ""
	if st.SourceRate != "" {
		rate = fmt.Sprintf("%s per second · played at %s×", decimals(ratio(st.SourceRate), 3), decimals(speed, 4))
	}
	remain := max(0, st.Duration-m.seekPosition())
	rows := [][2]string{
		{"File", env.file}, {"Pictures", rate}, {"Size", picture}, {"Format", strings.TrimPrefix(format, " · ")}, {"Decoder", decoder},
		{"Look", lookName(st.Look)}, {"Audio track", audioName}, {"Audio channels", layout}, {"Audio offset", fmt.Sprintf("%+.0f ms", st.AudioOffset*1000)},
		{"Subtitles", subName}, {"Ends at", now.Add(time.Duration(remain / speed * float64(time.Second))).Format("15:04")},
	}
	return append(m.timingDetails(&st, env.plan, env.timing, now), detailSection("Film", rows)...)
}

// lookName is the look's file name without its folder and extension.
func lookName(path string) string {
	if path == "" {
		return "From config.toml"
	}
	return strings.TrimSuffix(filepath.Base(path), ".toml")
}
