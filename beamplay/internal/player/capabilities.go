package player

import "beamplay/internal/config"

// Capabilities lists the optional services used by the input thread and its
// logs. The command that constructs the renderer and window wires these
// explicitly; nil means unsupported. A service can still reject an operation
// (e.g. the direct display cannot leave fullscreen). Run never type-probes.
// The render thread's Renderer.Run contract is unchanged.
type Capabilities struct {
	PlaybackBar   *PlaybackBarOptions
	Panel         PanelOutput
	PanelPointer  PanelPointer
	Playlist      *Playlist
	AB            ABSource
	Decay         DecaySource
	Compare       CompareSource
	Tune          TuneSource
	LookOrigin    LookOrigin
	SourceOrigin  SourceOrigin
	Start         StartSource
	Critical      CriticalEvents
	Audio         AudioControls
	Control       ControlSource
	Loader        ControlLoader
	Look          LookSwitcher
	Tracks        ControlTracks
	Redraw        StillRedraw
	DebandFailure func() string
	Diagnostics   func() Diagnostics
	RefreshTiming func() RefreshTiming
	Plan          func() *PlanInfo
	TimingFacts   func() TimingFacts
	MediaFile     func() string
	SlackSweep    *SlackSweep

	// LookUserConfig re-reads the launch config and flags on a look command,
	// with an optional non-fatal notice for the OSD/control status.
	LookUserConfig func() (config.Config, string, error)

	Startup              StartupWindow
	StateObserver        StateObserver
	LookObserver         LookObserver
	ControlWindow        ControlWindow
	Fullscreen           FullscreenWindow
	DefaultCursorVisible func() bool
}
