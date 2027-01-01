package player

import (
	"beamplay/internal/config"
	"beamplay/internal/gpu"
	"beamplay/internal/player/plan"
	"fmt"
	"io"
)

// debandParams adapts the pure parameter calculation to the GPU API.
func debandParams(c config.Config) gpu.Deband { return gpu.Deband(plan.DebandParams(c)) }

// debandDevice is the device's side of a deband that could not run.
type debandDevice interface{ DebandFailed() string }

// reportDeband logs event=deband-failed once when the deband (on) stops
// running: the device leaves the picture undebanded and skips it from then
// on (gpu.Device.DebandFailed) until the worker resets it, when a look is
// applied or another file loaded. reported is the cause already logged;
// the result is the one to keep.
func reportDeband(w io.Writer, d debandDevice, on bool, reported string) string {
	if !on {
		return reported
	}
	f := d.DebandFailed()
	if f != "" && f != reported {
		fmt.Fprintf(w, "event=deband-failed reason=%s\n", f)
	}
	return f
}
