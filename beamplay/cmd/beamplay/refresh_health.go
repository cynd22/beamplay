package main

import (
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"time"

	"beamplay/internal/present"
)

// healthLog writes what is needed to explain a missed refresh into the
// ordinary log, small enough to attach to an issue: one line for each time
// refreshes were missed (the first healthMissLines of them) and one a minute.
//
// "Lead" is how long before it was shown a picture had been handed over. It
// shrinks before refreshes are missed, so a minute without misses still shows
// how close it came.
type healthLog struct {
	w                      io.Writer
	start, minute          int64 // feedback timestamps, ns
	n, refreshes           uint64
	seen, missed, lines    uint64
	shortest, sum, slowest int64
	leads                  int64
	beam                   bool
}

const healthMissLines = 200

// refresh notes one shown picture. Input thread only.
func (h *healthLog) refresh(f present.Feedback, lead int64, leadOK, beam bool) {
	if f.Discarded || f.TimestampNS <= 0 {
		return
	}
	if h.start == 0 {
		h.start, h.minute = f.TimestampNS, f.TimestampNS
	}
	if f.TimestampNS-h.minute >= int64(time.Minute) {
		h.endMinute()
		h.minute = f.TimestampNS
	}
	h.refreshes++
	h.beam = h.beam || beam
	if leadOK {
		if h.leads == 0 || lead < h.shortest {
			h.shortest = lead
		}
		h.sum += lead
		h.leads++
	}
	if f.RenderBeginNS > 0 && f.PresentReturnNS > f.RenderBeginNS {
		h.slowest = max(h.slowest, f.PresentReturnNS-f.RenderBeginNS)
	}
}

// total notes the clock's miss count after the pictures so far; last is the
// one that revealed the gap.
func (h *healthLog) total(missed uint64, last present.Feedback, lead int64, beam bool) {
	if missed <= h.seen {
		return
	}
	n := missed - h.seen
	h.seen = missed
	h.missed += n
	h.lines++
	if h.lines > healthMissLines {
		return
	}
	fmt.Fprintf(h.w, "event=missed_refresh at_s=%.1f missed=%d total=%d beam=%t lead_ms=%.2f draw_ms=%.2f\n",
		float64(last.TimestampNS-h.start)/1e9, n, missed, beam, float64(lead)/1e6, float64(max(0, last.PresentReturnNS-last.RenderBeginNS))/1e6)
	if h.lines == healthMissLines {
		fmt.Fprintln(h.w, "event=missed_refresh more=counted_by_the_minute_only")
	}
}

func (h *healthLog) endMinute() {
	if h.refreshes == 0 {
		return
	}
	h.n++
	fmt.Fprintf(h.w, "event=minute n=%d refreshes=%d missed=%d beam=%t usual_lead_ms=%.2f shortest_lead_ms=%.2f slowest_draw_ms=%.2f\n",
		h.n, h.refreshes, h.missed, h.beam, float64(h.sum)/float64(max(1, h.leads))/1e6, float64(h.shortest)/1e6, float64(h.slowest)/1e6)
	h.refreshes, h.missed, h.shortest, h.sum, h.slowest, h.leads, h.beam = 0, 0, 0, 0, 0, 0, false
}

// timingWriter compresses a timing log named *.gz while it is written. A
// flush a second means a killed player loses at most the last second.
type timingWriter struct {
	f       *os.File
	gz      *gzip.Writer
	flushed time.Time
}

func newTimingWriter(f *os.File, compress bool) *timingWriter {
	t := &timingWriter{f: f, flushed: time.Now()}
	if compress {
		t.gz, _ = gzip.NewWriterLevel(f, gzip.BestSpeed) // the level is valid
	}
	return t
}

func (t *timingWriter) Write(b []byte) (int, error) {
	if t.gz == nil {
		return t.f.Write(b)
	}
	n, err := t.gz.Write(b)
	if err == nil && time.Since(t.flushed) >= time.Second {
		t.flushed = time.Now()
		err = t.gz.Flush()
	}
	return n, err
}

func (t *timingWriter) Close() error {
	if t.gz != nil {
		if err := t.gz.Close(); err != nil {
			t.f.Close()
			return err
		}
	}
	return t.f.Close()
}
