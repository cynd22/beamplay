package audio

// Device is one opened output, owned by the playback pump's goroutine.
// Reopening after an SDL device-change event happens there too, so it can
// never stall the render or input thread.
// An asynchronous output also implements NeedsStartupWarmup() bool: only a
// restart is primed with silence until queue consumption is observed.
type Device interface {
	SetSpeed(float64) error
	Resume() error
	Pause() error
	Clear() error
	Latency() (Latency, error)
	Close()
}

type DeviceFormat struct {
	Rate, Channels int
	PlannedSpeed   float64
}
