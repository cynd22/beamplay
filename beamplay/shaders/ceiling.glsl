// Brightness ceiling and clamp diagnostics
// Idea: Limit output to 95% of reported peak and turn invalid physical light into black.
// Why: The shader provides the brightness guarantee without a readback interlock.
// Settings: `peak_nits` supplies the panel peak, while `--count-clamps` enables diagnostics.
// Turn it on: The ceiling is always active on encoded output.
// Proof: Offscreen readbacks check the ceiling, quantization, dither and invalid channels.
// Not known: The guarantee depends on the peak supplied by the display probe.

bool clamp_required(vec3 emission) {
    vec3 nits = emission*U_SLOT_NITS;
    return any(isnan(nits)) || any(isinf(nits)) || any(lessThan(nits,vec3(0))) || any(greaterThan(nits,vec3(BP_HEADROOM*U_PEAK_NITS)));
}

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 9
// part: 1
// keys: peak_nits
// uniform: name=PeakNits glsl=U_PEAK_NITS pass=beam slot=5 width=1 host_only=false
// uniform: name=CountClamps glsl=U_COUNT_CLAMPS pass=beam slot=15 width=1 host_only=true
// uniform: name=MatchLevel glsl=U_MATCH_LEVEL pass=match slot=8 width=1 host_only=false
// uniform: name=MatchRatio glsl=U_MATCH_RATIO pass=match slot=9 width=1 host_only=false
// uniform: name=MatchSwap glsl=U_MATCH_SWAP pass=match slot=10 width=1 host_only=false
// uses: SlotNits
// precedence:
// idea: reviewed
//   Limit every output channel to 95% of the reported panel peak, including after
//   10-bit rounding. Non-finite physical light becomes zero before clamping.
//   Optional counters still report invalid or out-of-range light.
// why: reviewed
//   The shader is the brightness guarantee; a readback interlock added latency
//   without safety ([design notes](../DESIGN.md)).
// where: reviewed
//   [black_lift.glsl](../beamplay/shaders/black_lift.glsl): `physical_nits`;
//   [output.glsl](../beamplay/shaders/output.glsl): `output_code`;
//   [ceiling.glsl](../beamplay/shaders/ceiling.glsl): `clamp_required`;
//   [beam_output.glsl](../beamplay/shaders/beam_output.glsl): `beamplay` counts clamps.
//   `peak_nits` feeds `gpu.RefreshParameters`; `budget.Headroom` is fixed at 0.95.
//   `gpu/shim.c`: `bp_dispatch_halo` manages counters (`Config.Diag.CountClamps`,
//   a diagnostic field rather than a TOML key).
// run: reviewed
//   It is always applied to encoded output. Bright highlights exercise the clamp;
//   `--count-clamps` enables diagnostics, not a different brightness guarantee.
// check: draft
//   `gpu/clamp_test.go`: `TestClampCounterAndEncodedCeiling`,
//   `TestDitherAtPhysicalCeiling`, `TestClampFeedbackNeverChangesBeam`;
//   `gpu/output_reference_test.go`: `TestOutputNonfiniteBlack`.
//   Use readback for the limit rather than judging brightness by eye.
//
//   GPU required (offscreen):
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/gpu -run '^(TestClampCounterAndEncodedCeiling|TestDitherAtPhysicalCeiling|TestClampFeedbackNeverChangesBeam|TestOutputNonfiniteBlack)$'
//   ```
// unknown: reviewed
//   The software limit depends on the peak value supplied by the display probe.
// stage: native
// order: 60
// entries:
// borrowed: U_SLOT_NITS
// reference: budget:Clamp
// test: gpu:TestClampCounterAndEncodedCeiling
// exception: Helper functions retain their original signatures; no independent dispatch. The final clamp and optional counter remain in output.glsl and beam_output.glsl. Cross-feature inputs are retained to preserve the existing functions.
// end-beamplay-feature
