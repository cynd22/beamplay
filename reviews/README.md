# Research notes

These are dated research and evidence written during development, not current
operating instructions. Later code and guides may supersede their conclusions.
Raw session logs and throwaway probe patches were not published, so some
reproduction steps cannot be rerun as written. Selected probe sources, outputs
and worked examples were retained beside the notes where available.

The published notes are listed below; private development audits are omitted.

- [2026-11-08-track-switch-misses.md](2026-11-08-track-switch-misses.md): Missed refreshes around audio and subtitle switches.
- [2026-11-09-focus-misses.md](2026-11-09-focus-misses.md): Focus changes and missed flips.
- [2026-11-12-av-drift.md](2026-11-12-av-drift.md): Audio drift causes, correction and measurement limits.
- [2026-11-12-blur-busters-gaps.md](2026-11-12-blur-busters-gaps.md): Differences from the upstream beam simulation.
- [2026-11-12-colour-balanced-flash.md](2026-11-12-colour-balanced-flash.md): Experimental alignment of colour-channel flash timing.
- [2026-11-12-forum-deep.md](2026-11-12-forum-deep.md): Upstream discussion of film cadence, HDR and calibration.
- [2026-11-12-kms-direct-review.md](2026-11-12-kms-direct-review.md): Direct-display implementation review and remaining risks.
- [2026-11-12-lottes-fade.md](2026-11-12-lottes-fade.md): Leading-edge fade research and light-budget arithmetic.
- [2026-11-12-phosphor-decay-code.md](2026-11-12-phosphor-decay-code.md): Decay history, brightness and phase handling in the code.
- [2026-11-12-phosphor-decay-research.md](2026-11-12-phosphor-decay-research.md): Decay research and possible causes of the visible seam.
- [2026-11-12-phosphor-decay.md](2026-11-12-phosphor-decay.md): Combined decay findings and unresolved viewing questions.
- [2026-11-12-seam-adversary.md](2026-11-12-seam-adversary.md): Tests of the seam explanation, with retained probe artifacts.
- [2026-11-13-beam-correctness.md](2026-11-13-beam-correctness.md): The beam compared with a real tube.
- [2026-11-13-gamescope-distros-lease.md](2026-11-13-gamescope-distros-lease.md): gamescope, other systems and lending a monitor. The January 2027 note updates its part on lending.
- [2026-11-13-picture-test-cache.md](2026-11-13-picture-test-cache.md): Picture-test cache proposal and implementation boundaries.
- [2026-11-13-render-loop-holds.md](2026-11-13-render-loop-holds.md): Render-loop waits during playback transitions.
- [2026-11-13-seek-offset.md](2026-11-13-seek-offset.md): Audio alignment after seeks and restarts.
- [2026-11-13-test-time.md](2026-11-13-test-time.md): Measured test costs and faster check tiers.
- [2026-11-13-wine-wayland-fullscreen.md](2026-11-13-wine-wayland-fullscreen.md): When KWin can skip compositing a window.
- [2026-11-14-defect-review.md](2026-11-14-defect-review.md): Defects found after the code was reorganised.
- [2026-11-25-window-vs-direct-timing-slack.md](2026-11-25-window-vs-direct-timing-slack.md): How much delay a window and direct display can take.
- [2027-01-01-drm-lease.md](2027-01-01-drm-lease.md): Whether a player can borrow one monitor from the desktop.
- [crt-shader-design-2026-11.md](crt-shader-design-2026-11.md): Picture-feature design drawn from established CRT shaders.
- [halation-survey-2026-11.md](halation-survey-2026-11.md): Survey of glass glow and halation implementations.
- [perf-gpu-2026-11.md](perf-gpu-2026-11.md): GPU pipeline costs and performance experiments.
- [perf-rust-2026-11.md](perf-rust-2026-11.md): CPU costs and the case for retaining Go.
