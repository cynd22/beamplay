// PQ and HDR output encoding
// Idea: Encode physical light with the PQ HDR curve and send BT.2020 colour.
// Why: The desktop is always HDR, and absolute PQ matched its white in the recorded comparison.
// Settings: `pq_mapping` chooses the mapping and `reference_nits` sets the relative reference.
// Turn it on: Keep `pq_mapping = "absolute"`; switching to relative requires a restart.
// Proof: CPU curve tests and GPU readbacks check PQ values and headroom.
// Not known: Actual link bit depth and panel near-black response were not verified by the cited reviews.

// Named output uniforms and their owners: internal/crt/features.go.
// BP_HEADROOM is generated from budget.Headroom; the ceiling arithmetic stays here.
vec3 pq_encode(vec3 nits) {
    vec3 y = pow(max(nits,vec3(0))/10000.0,vec3(2610.0/16384.0));
    return pow((3424.0/4096.0+(2413.0/128.0)*y)/(1.0+(2392.0/128.0)*y),vec3(2523.0/32.0));
}

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 26
// part: 1
// keys: pq_mapping reference_nits
// uniform: name=ReferenceNits glsl=U_REFERENCE_NITS pass=beam slot=6 width=1 host_only=false
// uniform: name=AbsolutePQ glsl=U_ABSOLUTE_PQ pass=beam slot=7 width=1 host_only=false
// uniform: name=EncodeEnabled glsl=U_ENCODE_ENABLED pass=beam slot=14 width=1 host_only=false
// uses:
// precedence:
// idea: reviewed
//   PQ is the HDR curve that turns physical light levels into output codes.
//   The player sends PQ with BT.2020 colour, a wide set of RGB reference colours.
// why: reviewed
//   The desktop is always HDR; SDR looked washed out. Absolute PQ matched desktop
//   white in a desktop-white comparison ([design notes](../DESIGN.md)).
// where: reviewed
//   [pq.glsl](../beamplay/shaders/pq.glsl): `pq_encode`;
//   [output.glsl](../beamplay/shaders/output.glsl): `output_code`.
//   Keys `pq_mapping`, `reference_nits`; `player/native_run.go` initializes
//   `gpu.RefreshParameters.AbsolutePQ`/`Encode`; `gpu/gpu.go` packs them;
//   C `bp_dispatch_halo` runs the shader. CPU: `budget.Encode`, `PQEncode`.
// run: reviewed
//   Keep `pq_mapping = "absolute"`; `relative` is the retained alternative and
//   requires a restart. The recorded desktop-white reference was 270 nits [T1].
// check: draft
//   `budget/budget_test.go`: `TestPQKnownValuesAndMonotonicRoundTrip`;
//   `gpu/wrapper_output_test.go`: `TestGPUOutputPQBothHypothesesAndHeadroom`.
//   That desktop-white comparison is evidence for this desktop, not every compositor [T1].
//
//   CPU; no GPU required:
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/budget -run '^(TestPQKnownValuesAndMonotonicRoundTrip)$'
//   ```
//
//   GPU required (offscreen):
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/gpu -run '^(TestGPUOutputPQBothHypothesesAndHeadroom)$'
//   ```
// unknown: draft
//   The decay and adversarial reviews did not verify actual output link bit depth
//   or the panel's near-black response. HDR source files have no beam guarantees
//   (BUILD_SPEC §1).
// stage: native
// order: 50
// entries:
// borrowed:
// reference: budget:PQEncode
// test: gpu:TestGPUOutputPQBothHypothesesAndHeadroom
// exception: Helper functions retain their original signatures; no independent dispatch.
// end-beamplay-feature
