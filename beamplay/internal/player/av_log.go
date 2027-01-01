package player

import (
	"beamplay/internal/audio"
	"encoding/json"
	"io"
	"math"
	"time"
)

// A two-hour film adds 241 samples, plus boundaries and one early restart sample.
const avLogInterval = 30 * time.Second
const avLogRestartDelay = 2 * time.Second

type avLogState struct {
	generation    uint64
	paused, valid bool
	beam          bool
	device        string
	deviceChanges uint64
	track         int
	deviceOffset  float64
}

// avLog runs on the input owner, using one coherent audio status snapshot.
// VideoPTS is the media clock used to compute AVOffsetSeconds, rather than
// the independently published (and potentially older) Model.MediaPTS.
type avLog struct {
	origin, last time.Time
	state        avLogState
	seen         bool
	segment      uint64
	restarts     uint64
	early        time.Time
}

type avLogRow struct {
	Event        string  `json:"event"`
	Wall         string  `json:"wall_utc"`
	Elapsed      float64 `json:"elapsed_s"`
	Media        float64 `json:"media_s"`
	Offset       float64 `json:"offset_s"` // video minus estimated audible audio
	Device       string  `json:"device"`
	Beam         bool    `json:"beam"`
	Paused       bool    `json:"paused"`
	Valid        bool    `json:"valid"`
	Generation   uint64  `json:"generation"`
	Segment      uint64  `json:"segment"`
	Reason       string  `json:"reason"`
	DeviceOffset float64 `json:"device_offset_s"`
	// The free-run drift correction (internal/audio/drift.go): the
	// resampling ratio in effect, its correction over the planned speed,
	// the offset change since the anchor it is working off, and the offset
	// steps it ignored as not drift. Informational on boundary rows too.
	Ratio         float64 `json:"ratio"`
	CorrectionPPM float64 `json:"rate_correction_ppm"`
	DriftError    float64 `json:"drift_error_s"`
	DriftJumps    uint64  `json:"drift_jumps"`
	Restarts      uint64  `json:"restarts"`
}

func (l *avLog) record(w io.Writer, now time.Time, m *Model, beam bool, a audio.PlaybackStatus) {
	finite := func(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
	valid := a.HasAudio && a.Ready && !a.Paused && !m.Safety.Paused && !a.Closed && !a.EOF &&
		!a.StaleClock && a.Error == "" && a.Generation == m.SeekGeneration &&
		finite(a.VideoPTS) && finite(a.AVOffsetSeconds) && finite(a.DeviceOffset)
	state := avLogState{
		generation: m.SeekGeneration, paused: m.Safety.Paused, valid: valid,
		beam:   beam,
		device: a.DeviceName, deviceChanges: a.DeviceChanges, track: a.Track, deviceOffset: a.DeviceOffset,
	}
	if !finite(state.deviceOffset) {
		state.deviceOffset = 0
	}
	if a.Restarts != l.restarts {
		l.restarts = a.Restarts
		l.early = now.Add(avLogRestartDelay)
	}
	reason := "sample"
	switch {
	case !l.seen:
		reason = "start"
	case state.generation != l.state.generation:
		reason = "seek_or_load"
	case state.paused != l.state.paused:
		reason = "pause"
	case state.device != l.state.device || state.deviceChanges != l.state.deviceChanges:
		reason = "device"
	case state.track != l.state.track || state.deviceOffset != l.state.deviceOffset:
		reason = "audio_change"
	case state.valid != l.state.valid:
		reason = "availability"
	case state.beam != l.state.beam:
		reason = "beam"
	}
	early := !l.early.IsZero() && !now.Before(l.early)
	if reason == "sample" && (!valid || (now.Sub(l.last) < avLogInterval && !early)) {
		return
	}
	if valid && early {
		l.early = time.Time{}
	}
	if reason != "sample" {
		l.segment++
	}
	l.seen, l.state, l.last = true, state, now
	row := avLogRow{
		Event: "av_sync", Wall: now.UTC().Format(time.RFC3339Nano), Elapsed: now.Sub(l.origin).Seconds(),
		Media: a.VideoPTS, Offset: a.AVOffsetSeconds, Device: a.DeviceName, Beam: beam,
		Paused: state.paused, Valid: valid, Generation: state.generation,
		Segment: l.segment, Reason: reason, DeviceOffset: state.deviceOffset,
		CorrectionPPM: a.RateCorrection * 1e6, DriftError: a.DriftError, DriftJumps: a.DriftJumps,
		Restarts: a.Restarts,
	}
	if finite(a.Ratio) {
		row.Ratio = a.Ratio
	}
	if !finite(row.CorrectionPPM) || !finite(row.DriftError) {
		row.CorrectionPPM, row.DriftError = 0, 0
	}
	// Unavailable measurements are boundary markers, never regression samples.
	if !valid {
		row.Media, row.Offset = m.MediaPTS, 0
		if a.Generation != m.SeekGeneration {
			row.Media = m.SeekSeconds
		}
		if !finite(row.Media) {
			row.Media = 0
		}
	}
	_ = json.NewEncoder(w).Encode(row)
}
