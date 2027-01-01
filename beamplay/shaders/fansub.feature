// Fansub subtitle style
// Idea: Give ordinary dialogue a pale yellow outlined fansub style before the CRT passes.
// Why: The option aims for a 1990s fansub feel while retaining default file styling.
// Settings: User preferences `subtitle_style` and `subtitle_font` control the style and system fonts.
// Turn it on: Choose fansub90s in Settings → Subtitles, then restart the player.
// Proof: Offscreen libass and loader tests cover dialogue, signs, tags, fallback and unchanged file mode.
// Not known: Tube readability needs judgement, and some unpositioned signs or karaoke can be restyled.

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 32
// part: 1
// keys: subtitle_style subtitle_font
// uses:
// precedence:
// idea: reviewed
//   An optional fansub90s preference gives ordinary dialogue pale yellow outlined system-font text before the CRT picture passes.
// why: reviewed
//   The goal is the feel of 1990s fansubs without changing the default file styling or rewriting subtitle events.
// where: reviewed
//   User keys `subtitle_style` and `subtitle_font` live in `config/keys.go`. `subs/ass.go` and `subs/shim.c` configure libass selective style overrides; `player/subtitles.go` passes the launch preference through initial, cached and live-load selection. No shader uniform is added.
// run: reviewed
//   Choose Settings → Subtitles → Subtitle style → fansub90s, optionally set Fansub font families, then restart the player. Or set `subtitle_style = "fansub90s"` in the user config. The default is `file`; shaders cannot override these user preferences.
// check: reviewed
//   CPU/offscreen libass: `cd beamplay && . ./scripts/env.sh && go test ./internal/subs ./internal/config`. Focused loader checks: `go test ./internal/player -run '^TestFansub'` from that directory. Tests cover dialogue, signs, inline colour, karaoke, font fallback and unchanged file-mode fingerprints. No Vulkan device is needed.
// unknown: reviewed
//   The nostalgic feel and readability through the tube need a viewing judgement. Libass exempts explicitly positioned/moving signs, but unpositioned signs can be styled as dialogue. Inline tags still win. Ordinary karaoke loses colour highlighting when both style colours become yellow; positioned karaoke retains its style. Attachments are skipped in fansub mode, so signs also use system fonts and fallback.
// stage: none
// order: 0
// entries:
// borrowed:
// reference: subs:applyFansub
// test: subs:TestFansubStyle
// exception:
// end-beamplay-feature
