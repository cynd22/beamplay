package audio

import "math"

// nextTimelineBlock preserves positive timestamp gaps as silence: SDL queues
// samples, not timestamps. Keep each allocation to at most one queue target,
// and retain the future decoded block until all intervening silence is queued.
// At the start of a restart, the existing hold-until-due policy applies instead.
func (p *playbackPump) nextTimelineBlock(end float64, fill bool) (*Block, error) {
	b := p.pending
	p.pending = nil
	if b == nil {
		var err error
		b, err = p.decoder.Next()
		if err != nil {
			return b, err
		}
	}
	if b == nil || !fill || b.Rate != p.format.Rate || b.Channels != p.format.Channels {
		return b, nil
	}
	gap := b.PTS - end
	// Container rounding by a few milliseconds is not a missing interval.
	if gap <= .01 {
		return b, nil
	}
	frames := int(math.Round(math.Min(gap, math.Max(.01, p.queueTarget*p.ratio)) * float64(b.Rate)))
	silence, err := silenceBlock(b.Rate, b.Channels, frames)
	p.pending = b
	if err != nil {
		return nil, err
	}
	silence.PTS = end
	return silence, nil
}
