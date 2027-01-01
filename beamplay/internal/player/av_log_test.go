package player

import (
	"beamplay/internal/audio"
	"beamplay/internal/config"
	"bytes"
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"
)

func avRows(t *testing.T, b *bytes.Buffer) []avLogRow {
	t.Helper()
	var rows []avLogRow
	for _, line := range strings.Split(strings.TrimSpace(b.String()), "\n") {
		var row avLogRow
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatal(err)
		}
		rows = append(rows, row)
	}
	return rows
}

func TestAVLogFieldsAndFilmVolume(t *testing.T) {
	origin := time.Date(2000, 1, 2, 3, 4, 5, 0, time.UTC)
	l := avLog{origin: origin}
	m := NewModel(config.Default())
	m.MediaPTS = 99 // must use the audio snapshot's coherent video clock
	a := audio.PlaybackStatus{HasAudio: true, Ready: true, DeviceName: "DAC \"USB\"\n音", DeviceOffset: -.015, Ratio: 1.001 * (1 + 21e-6), RateCorrection: 21e-6, DriftError: .004, DriftJumps: 1}
	var b bytes.Buffer
	for ms := 0; ms <= 7200000; ms += 10 {
		a.VideoPTS = 120 + float64(ms)/1000
		a.AVOffsetSeconds = -.02 + float64(ms)/1000*.00001
		l.record(&b, origin.Add(time.Duration(ms)*time.Millisecond), &m, true, a)
	}
	rows := avRows(t, &b)
	if len(rows) != 241 {
		t.Fatalf("two-hour log: %d lines, want 241", len(rows))
	}
	first, last := rows[0], rows[len(rows)-1]
	if first.Event != "av_sync" || first.Wall != "2000-01-02T03:04:05Z" || first.Media != 120 || first.Offset != -.02 || first.Device != a.DeviceName || !first.Valid || !first.Beam || first.DeviceOffset != -.015 || first.Reason != "start" {
		t.Fatalf("first row: %+v", first)
	}
	if last.Elapsed != 7200 || last.Media != 7320 || last.Segment != first.Segment || last.Reason != "sample" {
		t.Fatalf("last row: %+v", last)
	}
	if math.Abs(last.CorrectionPPM-21) > 1e-9 || last.Ratio != a.Ratio || last.DriftError != .004 || last.DriftJumps != 1 {
		t.Fatalf("drift correction not logged: %+v", last)
	}
}

func TestAVLogBoundariesRejectOldAudio(t *testing.T) {
	origin := time.Now()
	l := avLog{origin: origin}
	m := NewModel(config.Default())
	a := audio.PlaybackStatus{HasAudio: true, Ready: true, DeviceName: "DAC", VideoPTS: 10, AVOffsetSeconds: .01}
	var b bytes.Buffer
	record := func() { l.record(&b, origin, &m, false, a) }
	record()
	m.SeekGeneration++ // both a seek and an in-place load use this generation
	record()           // audio still refers to the old movie position
	a.Generation++
	a.VideoPTS = 500
	record()
	m.Safety.Paused = true
	record()
	a.Paused = true
	record() // no redundant pause marker for the delayed audio status
	m.Safety.Paused = false
	record() // audio still paused: cannot use its old offset
	a.Paused = false
	record()
	a.DeviceChanges++ // reconnecting the same named device still re-anchors
	record()
	a.Track++
	record()
	a.DeviceOffset = .1
	record()
	rows := avRows(t, &b)
	want := []string{"start", "seek_or_load", "availability", "pause", "pause", "availability", "device", "audio_change", "audio_change"}
	if len(rows) != len(want) {
		t.Fatalf("rows: %+v", rows)
	}
	for i, row := range rows {
		if row.Reason != want[i] || row.Segment != uint64(i+1) {
			t.Errorf("row %d: %+v", i, row)
		}
	}
	for _, i := range []int{1, 3, 4} {
		if rows[i].Valid || rows[i].Media != 0 || rows[i].Offset != 0 {
			t.Errorf("stale measurement at boundary %d: %+v", i, rows[i])
		}
	}
}

func TestAVLogUnavailableDoesNotRepeatOrFit(t *testing.T) {
	for _, bad := range []audio.PlaybackStatus{
		{}, {HasAudio: true, Ready: true, Error: "device failed"},
		{HasAudio: true, Ready: true, StaleClock: true},
		{HasAudio: true, Ready: true, EOF: true},
		{HasAudio: true, Ready: true, AVOffsetSeconds: math.NaN()},
		{HasAudio: true, Ready: true, DeviceOffset: math.Inf(1)},
	} {
		origin := time.Now()
		l := avLog{origin: origin}
		m := NewModel(config.Default())
		var b bytes.Buffer
		for sec := 0; sec < 7200; sec++ {
			l.record(&b, origin.Add(time.Duration(sec)*time.Second), &m, false, bad)
		}
		rows := avRows(t, &b)
		if len(rows) != 1 || rows[0].Valid {
			t.Fatalf("unavailable audio: %+v", rows)
		}
	}
}

func TestAVLogEarlySampleAfterEveryRestart(t *testing.T) {
	origin := time.Now()
	l := avLog{origin: origin}
	m := NewModel(config.Default())
	a := audio.PlaybackStatus{HasAudio: true, Ready: true, Restarts: 1}
	var b bytes.Buffer
	for ms := 0; ms <= 66000; ms += 10 {
		if ms == 33000 {
			m.Safety.Paused, a.Paused = true, true
		}
		if ms == 34000 { // resume also restarts, without a seek generation
			m.Safety.Paused, a.Paused = false, false
			a.Restarts++
		}
		a.VideoPTS = float64(ms) / 1000
		a.AVOffsetSeconds = .003
		l.record(&b, origin.Add(time.Duration(ms)*time.Millisecond), &m, false, a)
	}
	rows := avRows(t, &b)
	want := []float64{0, 2, 32, 33, 34, 36, 66}
	if len(rows) != len(want) {
		t.Fatalf("rows: %+v", rows)
	}
	for i, elapsed := range want {
		if rows[i].Elapsed != elapsed {
			t.Errorf("row %d: elapsed %g, want %g", i, rows[i].Elapsed, elapsed)
		}
	}
	for _, i := range []int{1, 2, 5, 6} {
		if rows[i].Reason != "sample" || !rows[i].Valid || rows[i].Offset != .003 {
			t.Errorf("invalid early/periodic sample: %+v", rows[i])
		}
	}
}

func TestAVLogBeamBoundary(t *testing.T) {
	origin := time.Now()
	l := avLog{origin: origin}
	m := NewModel(config.Default())
	a := audio.PlaybackStatus{HasAudio: true, Ready: true, VideoPTS: 10, Restarts: 1}
	var b bytes.Buffer
	l.record(&b, origin, &m, false, a)
	for i, beam := range []bool{true, true, false} {
		a.VideoPTS += .01
		l.record(&b, origin.Add(time.Duration(i+1)*10*time.Millisecond), &m, beam, a)
	}
	rows := avRows(t, &b)
	if len(rows) != 3 || rows[1].Reason != "beam" || !rows[1].Beam || rows[2].Reason != "beam" || rows[2].Beam || rows[2].Restarts != 1 {
		t.Fatalf("beam boundaries %+v", rows)
	}
}
