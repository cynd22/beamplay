package crt

import (
	"beamplay/internal/crt/featurefile"
	"fmt"
	"strings"
)

// ShaderStandard describes the enforced contract and the actual legacy exceptions.
func ShaderStandard() []byte {
	var b strings.Builder
	b.WriteString(`# Shader feature files

**Generated page.** Edit [ShaderStandard](../beamplay/internal/crt/shader_docs.go)
for the text or [the shader files](../beamplay/shaders/) for feature metadata.
From ` + "`beamplay/`" + `, run ` + "`go generate ./internal/crt`" + `. Do not edit this page by hand.

This split changes where the shader is read, not the picture it draws.
A shader is a small program run on the graphics card. A stage here is one
existing program: native (beam and scanlines) or look (picture preparation).
A source file does not add a draw or an extra pass.

The standard for new feature files is:

- One feature per file, with one entry function per stage. Its shape is
  ` + "`vec4 name(ivec2 pos)`" + `: a pixel position goes in and red, green, blue
  and opacity come out. Helpers may stay beside that entry.
- Settings use only generated ` + "`U_*`" + ` names owned by the feature table.
  There are no numbered slots in feature code. A feature must not silently
  read another feature's settings. Existing shared reads are listed below.
  Texture inputs and pixel coordinates keep their existing stage bindings;
  no automated check enforces those bindings. This step does not turn them
  into table-generated parameters.
- Each file declares its stage and join order in its own editable metadata
  block. The embedded files build the Go feature table once, before rendering.
  The flash precedence rule is also in that block.
- The six documentation fields and their individual draft status live in the
  Details block below the code. Keep the full prose and history references;
  current implementation links must name the file that contains the function.
- Off means gone: at the off value, output must be bit-identical to a build
  without the feature. This is a required proof for a new optional feature,
  not a property this split establishes for every existing feature.
- Name an independent CPU reference and an existing test. Where only a partial
  reference or property test exists, say so. A test's existence is not proof
  that it covers every combination.
- The encoded picture must stay below the existing brightness ceiling.
  Sanitize non-finite channels once in physical_nits (black_lift.glsl), after
  adding emission, black lift and halo, before the physical clamp and PQ encode.
  Each invalid channel becomes zero light; finite neighbours keep their light.
  Ordinary black PQ/dither follows, including its tiny near-zero code noise.
  beamref.Output.Code mirrors this policy. ceiling.glsl only counts
  violations; pq.glsl and output.glsl rely on sanitized physical light and retain
  their finite arithmetic, including the final conservative encoded ceiling.
  Intermediate linear-light helpers are not encoded output and may exceed one.
  No added CPU work may run per refresh; joining these files happens once,
  before rendering. Existing phase and brightness-budget calculations remain.

` + "`TestShaderFileContracts`" + ` checks file ownership, stage/order, entry shape
and count, named inputs, complete metadata blocks, and that named tests and
references are real Go declarations. The legacy exceptions are explicit file
records, allowed only for a fixed list of today's legacy files in the test;
that list may only shrink. New files cannot opt out by declaring an exception.
A named CPU reference is checked only to exist, not to be independent or to
cover the feature. Texture inputs and pixel-coordinate bindings are unchecked.
The assembled identity test pins each whole function and every top-level declaration from
the pre-split shader, ignoring comments and whitespace. The first split allows only whole-function
reordering. A separate extraction moves the flash branches into named helpers;
the test substitutes their actual bodies back at three exact call sites before
checking the same original hashes. The separate halo change reverses only
argument plumbing and restores the unchanged initializer to its old global
position before checking hashes. The non-finite output change restores only its exact
non-finite fallback statement to the old ceiling assignment for this token
comparison; all finite arithmetic remains pinned. The pre-extraction RGBA grid
is unchanged. The window-resize fix pins its new look_scale function
separately; both PQ helpers and all fullscreen functions retain their original
hashes. No pixel fingerprint or flash-grid fixture changes.
The token test excludes the generic-only corrections for fractional MG widths,
unequal grille strengths and narrow fixed horizontal spots. Their behaviour has
separate arithmetic tests. The assembler removes these blocks from the common
and default grille beam programs, whose complete text is pinned byte for byte.
The spot skirt is compiled only for its two source-picture passes. The
token check pins its entry separately and verifies that the existing
programs only gained unused uniform aliases.
The glass-thickness halo has a separate look program. Its source
and uniforms are absent from the two older programs, including window
resizing. The token test pins its functions and uniform definitions
separately.
GPU tests establish picture behavior; the source checks do not
claim to prove off-value identity, the ceiling, or execution frequency.

The split keeps the old C dispatcher and uniform layouts. Most existing units
are helpers with different signatures, and some bodies implement several
features at once. These exceptions preserve exact function tokens; extracting
the remaining shared bodies would need separate exact pixel evidence. The halo
grille is now passed explicitly from the beam dispatch through output_code
and physical_nits to halo_nits; it is no longer a cross-file global.

## Editable metadata format (version 2)

Every local feature GLSL file has three parts, in this order:

1. The feature name on the first line, then exactly six labelled comment lines:
   Idea / Why / Settings / Turn it on / Proof / Not known.
   Each line is one short, plain sentence written from the long form; it must
   end with a period and cannot wrap onto a continuation line. These are hand
   written summaries, not concatenated paragraphs or generated headers.
2. The GLSL code, with its implementation comments retained.
3. A trailing Details comment block containing the full prose, test commands,
   history references, per-field review status and machine contract.

The first line is ` + "`// Feature name`" + `; the next is
` + "`// Idea: One sentence.`" + `, followed by the other five labels in that order.
The Details block begins with ` + "`// Details (beamplay-feature: 2)`" + `, then
this one-line legend:

` + "```text\n" + featurefile.Legend + "```" + `

It ends with ` + "`// end-beamplay-feature`" + `, after all code. Each intervening
line is ` + "`// key: value`" + `; an empty scalar value is allowed.
Values starting with a double quote use Go quoted-string escapes (for example,
to preserve a trailing space without trailing whitespace in the file). Otherwise
values are literal text. A bare ` + "`//`" + ` is an empty prose continuation.
A nonempty continuation starts with exactly ` + "`//   `" + ` (three spaces after the slashes).
Continuations preserve their text and newlines, including empty lines and
trailing spaces. There is no interpolation or dependency on TOML.
Unknown or duplicate scalar keys, missing keys and malformed records are errors.
Version 1 blocks are rejected; there is no second editable registry or fallback.

Machine fields are labelled, one record per line. For example:

` + "```text" + `
// uniform: name=DecayTau glsl=U_DECAY_TAU pass=beam slot=18 width=1 host_only=false
// shared-key: setting=crt_hz reason=The tube-rate feature owns the requested cadence.
` + "```" + `

Uniform field labels may be reordered, but all six are required exactly once.
The legend defines them: name is the Go packing field; glsl the shader alias;
pass the logical mode; slot the original component offset; width the number of
components; host_only says whether C reads the value instead of GLSL.
A shared-key record names the setting and explains its dependency in plain words.
Neither record uses prose continuations. Omit records when the list is empty.

Required scalar keys:

| Key | Value |
|---|---|
| feature-order | Positive integer preserving the feature/document/uniform order. |
| part | Positive integer preserving file order within that feature. |
| keys | Space-separated owned config keys; empty means none. |
| uses | Space-separated Go uniform names read from other features. |
| precedence | Flash branch rule, or empty. |
| idea, why, where, run, check, unknown | Each value is ` + "`reviewed`" + ` or ` + "`draft`" + `; its continuation lines hold the complete long-form text. |
| stage | ` + "`native`" + ` or ` + "`look`" + `; ` + "`none`" + ` for a feature without a local GLSL body. |
| order | Positive join order in that stage; 0 for stage none. |
| entries | Space-separated pixel entry function names; empty for helpers. |
| borrowed | Space-separated GLSL names owned by other features and read by this file. |
| reference | Existing CPU package:symbol (methods use package:Type.Method); may be empty only with a pinned legacy exception. |
| test | Existing proving package:TestName. |
| exception | Exact legacy departure and its reason; empty if fully standard. |

For a feature spanning several existing files, repeat its name, six summaries
and common Details fields exactly in each part; the loader checks agreement and
keeps one owner in the table. Only part and the stage-through-exception fields
differ. This intentional duplication means opening any part explains the feature;
editing its description requires updating the other parts too. Parts and feature
orders must be contiguous from 1, independent of directory enumeration or shader
join order. Documentation generation shows the six summary sentences first,
then the complete long form and machine information; draft status remains attached
to each long-form field and is not promoted by shortening it.

CPU-only features, generated external passes and calibration get a small
` + "`.feature`" + ` file beside the shaders, with the same summary and Details block
but no code between them, and stage none. They are embedded but never joined
into a GLSL program. Their test and reference identify existing coverage;
the prose states its limits. The generated uniform definitions and external
reference sidecar are not feature files.

A complete example is [decay.glsl](../beamplay/shaders/decay.glsl). Its long form
keeps the approved 0.25 value separate from calibration: no other amount was
compared on a display. The file retains its helper-signature exception; new
feature files cannot claim one. The format uses the Go standard library only.
The shaders package owns the embedded files and assembled strings; the small
featurefile parser has no GPU dependency, and internal/crt exposes the table.
No files are read from disk during playback and no parsing runs per refresh.

The name, feature-order, Idea and Settings lines and keys also build the
library's shader editor: ` + "`beamplay config keys --json`" + ` names each key's
feature, and the editor shows one group per feature with those two sentences
on top (beamplay/ui/README.md, "Shader editor"). A new file's keys appear there
without a UI change, so write those two lines for someone tuning a picture.

Run ` + "`(cd beamplay && go generate ./internal/crt)`" + ` after editing metadata to
refresh derived documentation and uniform definitions. The generator never
rewrites source summaries, code or Details. The migration fixture is deliberately
updated for the summary representation and corrected source links; its three
production layout hashes stay unchanged. Shader-token, pixel and flash-grid
baselines are never regenerated for this format change.

## Current files and exceptions

The order column is the join order within the named stage. “Borrowed” lists
the exact existing generated inputs owned by other features. A dash means none.

| File | Stage/order | Entry | CPU reference | Test | Exception | Borrowed |
|---|---|---|---|---|---|---|
`)
	for _, stage := range []string{"native", "look"} {
		for _, s := range ShaderFiles(stage) {
			entry, ref, borrowed := strings.Join(s.Entries, ", "), s.Reference, strings.Join(s.Borrowed, ", ")
			if entry == "" {
				entry = "—"
			}
			if ref == "" {
				ref = "none"
			}
			if borrowed == "" {
				borrowed = "—"
			}
			fmt.Fprintf(&b, "| [%s](../beamplay/shaders/%s) | %s/%d | %s | %s | %s | %s | %s |\n", s.File, s.File, s.Stage, s.Order, entry, ref, s.Test, s.Exception, borrowed)
		}
	}
	b.WriteString("\n## Features still sharing code or outside these files\n\n")
	b.WriteString("Flash length, minimum flash, hand-off, decay and colour balance have their own files; flash.glsl only selects the branches. These scalar helpers retain their existing inputs rather than adopting a new pixel-entry signature. Output dither, PQ scaling and final quantization remain together in output_code (output.glsl). Mask, damper, halo weighting and clamp counting remain in beamplay (beam_output.glsl). Video-link filtering remains with tube colour; horizontal bloom remains with the horizontal spot. Splitting these bodies would change function tokens.\n\n")
	b.WriteString("Tube cadence, fph slew, brightness budget and source colour interpretation are CPU features. Deband belongs to libplacebo's generated shader, and the optional guest shader is external code. Their descriptions live in .feature files, without pretend GLSL bodies. Geometry has a helper here, but its fitting decisions stay on the CPU. Decay calibration constructs a separate runtime header in calibration/decay.go; its pan aliases are excluded from the production token proof only after checking their exact definitions and absence of production reads. Fansub styling belongs to CPU/libass. Neither adds a production shader source unit. Neither the uniform-definition file nor the external reference sidecar is a feature file.\n\n")
	b.WriteString("Colour-balanced flash has the broad compiled-without-feature identity matrix in gpu/flash_balance_test.go. Glass diffusion now has a full CPU image reference and exact zero-versus-absent checks of the skipped graph and composing shader in gpu/image_reference_test.go (finite opaque inputs, float16/32). Its exception is removed. Deflicker now has one unchanged dispatch per file, with independent sampled-luma and exposure-gain references; its exception is removed. Window resizing now reads every contributing source pixel in linear light and uses integer footprint boundaries. Independent CPU comparisons cover large reductions and black boundaries; its exception is removed. Shared helpers, coupled output/dither/clamp, horizontal bloom and shared glass preparation still need restructuring. No new claim is made about other legacy off values. All existing tests and the unchanged golden fingerprints remain required.\n")
	return []byte(b.String())
}
