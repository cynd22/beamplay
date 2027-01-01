// Package crt names the picture features and the uniform layout shared by Go and GLSL.
// Metadata is embedded beside the shaders and parsed with pure Go before rendering.
package crt

//go:generate go run ./cmd/generate

import (
	"beamplay/internal/crt/featurefile"
	"beamplay/shaders"
)

// The public contract stays here; the dependency-free parser shares its types
// with the embedded shader assembler to avoid an import cycle.
type Uniform = featurefile.Uniform
type SharedKey = featurefile.SharedKey
type Summary = featurefile.Summary
type Documentation = featurefile.Documentation
type ShaderFile = featurefile.ShaderFile
type Feature = featurefile.Feature

// Introduction explains the vocabulary and custom-shader procedure.
const Introduction = "# What each picture feature does\n" +
	"\n" +
	"Fields still marked draft retain claims that have not been checked by a review.\n" +
	"A **CRT** is a picture tube; its **phosphors** are the materials that glow.\n" +
	"A **source frame** is one video picture; a **refresh** is one panel redraw\n" +
	"(4.17 ms at nominal 240 Hz; this panel measures 239.998 Hz, see [machine assumptions](machine-assumptions.md)). **fph** means panel refreshes per tube cycle.\n" +
	"A **field** here is the prepared picture held for a tube cycle, not an\n" +
	"interlaced video field. A **slot** is the allowed peak of a beam flash;\n" +
	"**nits** measure light output.\n" +
	"A **seam** is a visible horizontal join in the rolling picture: it may look\n" +
	"like a dim line, fixed in place or travelling vertically.\n" +
	"A **hand-off** is where one refresh or tube picture gives way to the next;\n" +
	"on screen, a mismatch there can show as that line or a step in moving detail.\n" +
	"\n" +
	"Shader links point into `beamplay/shaders/`. Other code and test paths below\n" +
	"are relative to `beamplay/internal/`. Tests are pointers to existing coverage,\n" +
	"not claims that they all ran. Settings are TOML keys for a\n" +
	"custom shader used through `play --look PATH FILE` or the UI's shader editor,\n" +
	"unless a different route is stated. Native beam features pass through\n" +
	"`gpu/gpu.go` (`refreshParameters`) and C `gpu/shim.c` (`bp_dispatch_halo`);\n" +
	"the per-frame look passes use `gpu/look.go` and C `bp_look_pass`.\n" +
	"These are recipes for later use, not a request for display tests.\n" +
	"Beam viewing stays at 96 Hz or above. Commands below start at the repository\n" +
	"root (each in a fresh shell or subshell). CPU checks need the build libraries;\n" +
	"checks marked **GPU required** also need a working offscreen Vulkan device.\n" +
	"They open no window. A passing numerical test does not settle the appearance.\n" +
	"\n" +
	"## Make and load a custom shader\n" +
	"\n" +
	"In the library use View → Shaders → Edit Shader… → Duplicate as custom…,\n" +
	"name the copy, change its settings, then select its name from the Shaders menu.\n" +
	"Each field saves when validated. Some cadence keys are read-only in the\n" +
	"editor; edit the TOML file directly for those.\n" +
	"The editor stores it under `~/.config/beamplay/shaders/`. Alternatively, from\n" +
	"the repository root, copy a preset and edit the TOML text:\n" +
	"\n" +
	"```sh\n" +
	"mkdir -p ~/.config/beamplay/shaders\n" +
	"cp beamplay/presets/sd480.toml ~/.config/beamplay/shaders/my-sd480.toml\n" +
	"```\n" +
	"\n" +
	"Load that file in the plain player with this command (substitute your output\n" +
	"and media file). It opens playback; run it yourself when ready to watch:\n" +
	"\n" +
	"```sh\n" +
	"beamplay/beamplay play --output DP-1 --fullscreen \\\n" +
	"  --timing-log ./beamplay/logs/custom-shader.jsonl --look ~/.config/beamplay/shaders/my-sd480.toml FILE\n" +
	"```\n" +
	"\n" +
	"Shader files layer picture keys over the user\n" +
	"config; output, window, audio and subtitle preferences stay in that config. The feature\n" +
	"recipes below use [this custom-file procedure](#make-and-load-a-custom-shader).\n" +
	"To inspect accepted keys and defaults without opening playback:\n" +
	"\n" +
	"```sh\n" +
	"beamplay/beamplay config keys --json\n" +
	"```\n" +
	"\n"

// Features is built once from the embedded editable shader and .feature files.
// Ownership is unique per logical pass; sharing never duplicates a slot.
var Features = shaders.Features()
