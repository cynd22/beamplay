package main

import "beamplay/internal/player"

// nativeCapabilities is the wiring for media playback, A/B and compare.
// Assigning the concrete renderer here makes a missing method a build error.
func nativeCapabilities(r *player.NativeRenderer) player.Capabilities {
	return player.Capabilities{
		AB: r, Decay: r, Compare: r, Tune: r, LookOrigin: r, SourceOrigin: r, Start: r,
		Critical: r, Audio: r, Control: r, Loader: r, Look: r, Tracks: r, Redraw: r,
		DebandFailure: r.DebandFailure, Diagnostics: r.Diagnostics,
		RefreshTiming: r.TakeRefreshTiming, Plan: r.Plan, TimingFacts: r.TimingFacts, MediaFile: r.MediaFile,
	}
}

// playCapabilities adds the launch config reader only for normal playback.
// Preset comparisons and calibration keep their explicit, fixed configs.
func playCapabilities(r *player.NativeRenderer, o playOptions) player.Capabilities {
	caps := nativeCapabilities(r)
	caps.LookUserConfig = o.ReloadUser
	if o.PlaybackBar {
		caps.PlaybackBar = &player.PlaybackBarOptions{Direct: o.KMS}
	}
	caps.Panel = r
	caps.SlackSweep = r.SlackSweep
	caps.Playlist = o.Playlist
	return caps
}

// windowCapabilities keeps the log's observing hooks while referring directly
// to the display for services that need no logging. Both modes retain the same
// service interfaces: KMS implements desktop cursor/input as no-ops and rejects
// leaving fullscreen. Omitting those stubs would change control replies/status.
func windowCapabilities(caps player.Capabilities, w *presentLog) player.Capabilities {
	caps.Startup = w.NativeDisplay

	if caps.Panel != nil && (!w.KMS() || caps.PlaybackBar != nil) {
		caps.PanelPointer = w.NativeDisplay
	}
	caps.StateObserver, caps.LookObserver = w, w
	caps.ControlWindow = w.NativeDisplay
	caps.DefaultCursorVisible = w.DefaultCursorVisible
	caps.Fullscreen = w // SetFullscreen records the transition in the log.
	return caps
}

// patternCapabilities supplies only the services used by synthetic patterns.
func patternCapabilities(r *player.PatternRenderer) player.Capabilities {
	return player.Capabilities{Critical: r, Audio: r, Decay: r}
}
