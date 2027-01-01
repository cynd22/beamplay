package audio

import (
	"math"
	"time"
)

// Offset steps are observed on the audio owner, never on the refresh thread.
// Keep sample-count and timestamp evidence: queued-end minus queue length can
// jump without the sample actually playing changing (a timestamp gap).
type offsetStep struct {
	Event         string  `json:"event"`
	Generation    uint64  `json:"generation"`
	Restarts      uint64  `json:"restarts"`
	Span          float64 `json:"span_s"`
	VideoAdvance  float64 `json:"video_advance_s"`
	AudioAdvance  float64 `json:"estimated_audio_advance_s"`
	ClockResidual float64 `json:"clock_minus_wall_s"`
	Offset        float64 `json:"offset_s"`
	Change        float64 `json:"offset_change_s"`
	QueueBefore   float64 `json:"queue_before_refill_s"`
	QueueAfter    float64 `json:"queue_after_refill_s"`
	Backend       float64 `json:"backend_s"`
	Queued        float64 `json:"queued_media_s"`
	TimestampGap  float64 `json:"timestamp_gap_s"`
	EmptyTicks    uint64  `json:"empty_queue_ticks"`
	MaxTick       float64 `json:"max_owner_tick_s"`
	Stale         bool    `json:"stale_clock"`
}

type offsetTrace struct {
	at, last                      time.Time
	video, audio, offset          float64
	queued, timestampGap, maxTick float64
	expected                      float64
	emptyTicks                    uint64
}

func (d *offsetTrace) record(p *playbackPump, at time.Time, c Clock, before, queued, gap float64, restarted bool) {
	s := p.status
	if restarted || d.at.IsZero() {
		// Restart preparation has already sampled a fresh clock; exclude its
		// work from the interval following that sample.
		if restarted {
			at = p.now()
		}
		*d = offsetTrace{at: at, last: at, video: s.VideoPTS, audio: s.AudioPTS, offset: s.AVOffsetSeconds}
		return
	}
	d.queued += queued
	d.timestampGap += gap
	tick := at.Sub(d.last).Seconds()
	d.expected += tick * c.PlannedSpeed
	d.maxTick = max(d.maxTick, tick)
	d.last = at
	if before <= 0 && !s.EOF {
		d.emptyTicks++
	}
	change := s.AVOffsetSeconds - d.offset
	if math.Abs(change) < .030 {
		return
	}
	span := at.Sub(d.at).Seconds()
	p.logOffsetStep(offsetStep{
		Event: "audio_offset_step", Generation: c.Generation, Restarts: s.Restarts,
		Span: span, VideoAdvance: s.VideoPTS - d.video, AudioAdvance: s.AudioPTS - d.audio,
		ClockResidual: s.VideoPTS - d.video - d.expected,
		Offset:        s.AVOffsetSeconds, Change: change, QueueBefore: before,
		QueueAfter: s.Latency.QueueSeconds, Backend: s.Latency.BackendBufferSeconds,
		Queued: d.queued, TimestampGap: d.timestampGap, EmptyTicks: d.emptyTicks,
		MaxTick: d.maxTick, Stale: s.StaleClock,
	})
	*d = offsetTrace{at: at, last: at, video: s.VideoPTS, audio: s.AudioPTS, offset: s.AVOffsetSeconds}
}
