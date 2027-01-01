// Package pacer predicts compositor draw windows using monotonic nanoseconds.
// It never reads a clock or sleeps. A client cannot infer compositor draw time
// from flip latency: queueing and compositor work are indistinguishable there.
package pacer

// Parameters are measured priors, not hardware guarantees.
type Parameters struct{ LeadNS, DrawNS, MarginNS, RefreshNS, ClientNS int64 }

func Defaults() Parameters { return Parameters{4_450_000, 1_330_000, 200_000, 4_166_667, 600_000} }

type Estimator struct {
	P                    Parameters
	flip, period, client int64
}
type Window struct {
	FlipNS, StartNS, EndNS, SubmitByNS int64
	Valid                              bool
}

func New(p Parameters) *Estimator { return &Estimator{P: p, client: p.ClientNS} }

// Feedback anchors the grid at an actual flip. Repeated/out-of-order feedback
// is ignored. A skipped refresh advances the grid without inventing draw time.
func (e *Estimator) Feedback(flip, period int64) {
	if flip <= e.flip || period <= 0 {
		return
	}
	e.flip, e.period = flip, period
}

// Complete measures our own submission-to-completion cost, never flip latency.
// Spikes raise the estimate immediately; each completed sample decays it 2%.
func (e *Estimator) Complete(submit, complete int64) {
	if complete < submit || submit <= 0 {
		return
	}
	e.client = max(e.P.ClientNS, e.client*98/100, complete-submit)
}
func (e *Estimator) Period() int64 {
	if e.period > 0 {
		return e.period
	}
	return e.P.RefreshNS
}

// ForFlip answers the deadline for refresh N, identified by its flip time.
func (e *Estimator) ForFlip(flip int64) Window {
	start := flip - e.P.LeadNS
	return Window{flip, start, start + e.P.DrawNS, start - e.client - e.P.MarginNS, e.flip > 0}
}

// Next chooses the first refresh whose client deadline has not passed. After
// a feedback gap of eight periods predictions are withdrawn until feedback.
func (e *Estimator) Next(now int64) Window {
	p := e.Period()
	if e.flip <= 0 || p <= 0 || now-e.flip > 8*p {
		return Window{}
	}
	n := (now+e.P.LeadNS+e.client+e.P.MarginNS-e.flip)/p + 1
	if n < 1 {
		n = 1
	}
	return e.ForFlip(e.flip + n*p)
}

// Job returns the earliest safe start for a job of cost ns. ok=false means no
// bounded free interval exists (or timing is stale); callers must explicitly
// choose their fallback rather than wait forever. The refresh pass has its
// own reserved interval immediately before the compositor draw window.
func (e *Estimator) Job(now, ns int64) (start int64, w Window, ok bool) {
	p := e.Period()
	w = e.Next(now)
	if !w.Valid || ns < 0 || ns > p-e.P.DrawNS-e.client-3*e.P.MarginNS {
		return now, w, false
	}
	// Find the protected interval containing or immediately following now.
	n := (now - e.flip + e.P.LeadNS) / p
	for k := n - 1; k <= n+3; k++ {
		x := e.ForFlip(e.flip + k*p)
		begin := x.SubmitByNS - e.P.MarginNS
		end := x.EndNS + e.P.MarginNS
		if now >= end {
			continue
		}
		if now+ns <= begin {
			return now, x, true
		}
		now = end
	}
	return now, w, false
}
