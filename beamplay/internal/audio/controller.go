package audio

import "math"

// Controller is owned by the audio goroutine. AudioPTS is the media position
// submitted to the device; output latency converts it to heard media time.
// Positive DeviceOffset shifts reported heard time forward; a negative value
// accounts for additional unreported acoustic latency. Reset on seek/device
// changes, preserving the saved calibration offset.
type Controller struct {
	integral     float64
	DeviceOffset float64
}

func (p *Controller) Reset() { p.integral = 0 }
func (p *Controller) Ratio(plannedSpeed, videoPTS, audioPTS, deviceLatency, dt float64) float64 {
	err := videoPTS - (audioPTS - deviceLatency*plannedSpeed + p.DeviceOffset)
	if dt > 0 {
		// At the ±0.1% correction ceiling the integral alone must be able to
		// remove steady device drift; a tighter cap leaves a permanent A/V error.
		p.integral = math.Max(-.05, math.Min(.05, p.integral+err*dt))
	}
	correction := math.Max(-.001, math.Min(.001, .08*err+.02*p.integral))
	return plannedSpeed * (1 + correction)
}

// Offset is Ratio's A/V error term; the drift tests measure with it.
func (p *Controller) Offset(videoPTS, audioPTS, deviceLatency, plannedSpeed float64) float64 {
	return videoPTS - (audioPTS - deviceLatency*plannedSpeed + p.DeviceOffset)
}
