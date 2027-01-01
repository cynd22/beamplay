package player

import (
	"image"
	"image/draw"
	"strings"
	"time"

	"beamplay/internal/panel"
)

const toastDuration = 3 * time.Second

type playbackNoticeState struct {
	initialized bool
	file, look  string
	entry       int
	media       *MediaTracks
	audio, sub  int
	deband      bool
	deflicker   float64
	debandError string
	beam        bool
	tracksReady bool
	saveAt      time.Time
}

func (b *playbackUI) notice(text string, alarm bool, now time.Time) {
	if !alarm && b.toast.Alarm && now.Before(b.toastUntil) {
		return
	}
	b.toast = panel.Toast{Text: text, Alarm: alarm}
	b.toastUntil = now.Add(toastDuration)
	b.dirty = true
}

func (b *playbackUI) expireToast(now time.Time) {
	if b.toast.Text != "" && !now.Before(b.toastUntil) {
		b.toast = panel.Toast{}
		b.dirty = true
	}
}

func (b *playbackUI) observe(m *Model, beam, manualBeam bool, now time.Time) {
	l, old := b.owner.looks, b.observed
	next := playbackNoticeState{initialized: true, audio: -1, sub: -1, look: m.lookPath, beam: beam}
	if l.src != nil {
		next.file = l.src.MediaFile()
		if a := l.src.ControlAudio(); a != nil {
			next.audio = a.Status().Track
		}
	}
	if l.tracks != nil {
		next.media, next.sub = l.tracks.MediaTracks(), l.tracks.SubtitleTrack()
	}
	next.tracksReady = m.MediaReady && next.media != nil
	if b.playlist != nil {
		next.entry, _ = b.playlist.indexAndCount()
		if !b.playlistStarted && m.MediaReady && next.file != "" {
			// A playlist entry can require replacing the player process.
			// Announce its first playable picture on that path too.
			b.playlistStarted = true
			b.notice("now playing · "+fileTitle(next.file), false, now)
		}
	}
	cfg := m.lookConfig()
	next.deband, next.deflicker = cfg.Deband, cfg.Deflicker
	if next.deflicker > 0 {
		b.deflickerLevel = next.deflicker
	}
	if l.debandError != nil {
		next.debandError = l.debandError()
	}
	if m.tune != nil {
		next.saveAt = m.tune.textAt
		if next.saveAt != old.saveAt && now.Sub(next.saveAt) < toastDuration {
			switch {
			case m.tune.text == "SAVE FAILED" && !strings.HasPrefix(b.toast.Text, "save failed · "):
				b.notice("save failed", true, now)
			case strings.HasPrefix(m.tune.text, "SAVED "):
				b.notice("saved · "+strings.TrimPrefix(m.tune.text, "SAVED "), false, now)
			}
		}
	}
	b.observed = next
	if !old.initialized {
		return
	}
	fileChanged := old.file != next.file || old.entry != next.entry
	if fileChanged && old.file != "" && next.file != "" {
		b.notice("now playing · "+fileTitle(next.file), false, now)
	}
	if old.look != next.look && !fileChanged {
		b.notice("look · "+b.lookTitle(next.look), false, now)
	}
	if !fileChanged && old.tracksReady && next.tracksReady && old.media == next.media {
		if old.audio >= 0 && next.audio >= 0 && old.audio != next.audio {
			audio, _ := availableTracks(next.media)
			_, name := trackText(audio, next.audio)
			b.notice("audio · "+name, false, now)
		}
		if old.sub != next.sub {
			_, subs := availableTracks(next.media)
			_, name := trackText(subs, next.sub)
			if next.sub == -1 {
				name = "off"
			}
			b.notice("subtitles · "+name, false, now)
		}
	}
	// A different look can change its source defaults as well. Its name is
	// the confirmation in that case.
	if old.look == next.look && !fileChanged {
		var fixes []string
		if old.deband != next.deband {
			fixes = append(fixes, "deband "+onOff(next.deband))
		}
		if old.deflicker != next.deflicker {
			fixes = append(fixes, "deflicker "+onOff(next.deflicker > 0))
		}
		if len(fixes) > 0 {
			b.notice(strings.Join(fixes, " · "), false, now)
		}
	}
	if next.debandError != "" && next.debandError != old.debandError {
		b.notice("deband failed · "+next.debandError, true, now)
	}
	if old.beam && !beam {
		reason := m.beamReason()
		if strings.HasPrefix(m.Message, "MEDIA ERROR") {
			reason = m.Message
		}
		if reason != "" {
			b.notice("beam off · "+strings.ToLower(reason), true, now)
		} else if !manualBeam {
			b.notice("beam off · playback timing changed", true, now)
		}
	}
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

func (b *playbackUI) lookTitle(path string) string {
	if b.shaderPath != path {
		b.shaderPath = path
		b.shaderName = shaderTitle(path)
		if path != "" {
			b.shaderName = namedShader(path)
		}
	}
	if b.shaderName == "" {
		return shaderTitle(path)
	}
	return b.shaderName
}

// The atlas keeps the upload proportional to the surfaces. A toast can sit at the
// top of the picture without uploading the gap between it and the bar.
func (b *playbackUI) upload(main, menu *image.RGBA, menuRect image.Rectangle) error {
	var toastRect image.Rectangle
	var toast *image.RGBA
	if b.toast.Text != "" {
		toastRect, toast = b.kit.ToastImage(b.size, b.toast)
	}
	if menu == nil && toast == nil {
		return b.owner.output.SetPanel(main)
	}
	var regions [3]image.Rectangle
	var bitmaps = [3]*image.RGBA{main, menu, toast}
	if main != nil {
		regions[0] = image.Rectangle{Min: b.size.Sub(main.Bounds().Size()), Max: b.size}
	}
	regions[1], regions[2] = menuRect, toastRect
	width, height := 0, 0
	for i, bitmap := range bitmaps {
		if bitmap != nil {
			width = max(width, regions[i].Dx())
			height += regions[i].Dy()
		}
	}
	bounds := image.Rect(0, 0, width, height)
	if b.atlas == nil || b.atlas.Rect != bounds {
		b.atlas = image.NewRGBA(bounds)
	}
	y := 0
	for i, bitmap := range bitmaps {
		if bitmap != nil {
			area := image.Rect(0, y, regions[i].Dx(), y+regions[i].Dy())
			draw.Draw(b.atlas, area, bitmap, bitmap.Bounds().Min, draw.Src)
			y = area.Max.Y
		}
	}
	return b.owner.output.SetPanel(b.atlas, regions[:]...)
}
