// Black lift
// Idea: Add a little steady grey light inside the picture after the grille.
// Why: Black lift is 0.2 nits because zero let lines show in full dark.
// Settings: `black_lift` sets this added light in nits.
// Turn it on: Use `black_lift = 0.2` as in the default shaders, or 0 to disable it.
// Proof: Offscreen tests check that picture blacks lift while bars stay off.
// Not known: The chosen value is not an established optimum for other panels or sources.

// Only called inside the picture frame (output_code returns 0 outside it).
vec3 physical_nits(vec3 emission, ivec2 pos, vec3 halo_grille) {
    vec3 nits = emission*U_SLOT_NITS + vec3(U_BLACK_LIFT) + halo_nits(pos, halo_grille);
    // Sanitize each channel once, after all light additions and before clamping (§ shader standard).
    for (int ch=0;ch<3;ch++) {
        if (isnan(nits[ch]) || isinf(nits[ch])) nits[ch]=0.0;
        else nits[ch]=clamp(nits[ch],0.0,BP_HEADROOM*U_PEAK_NITS);
    }
    return nits;
}

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 4
// part: 1
// keys: black_lift
// uniform: name=BlackLift glsl=U_BLACK_LIFT pass=beam slot=19 width=1 host_only=false
// uses: PictureLeft PictureTop PictureRight PictureBottom
// precedence:
// idea: reviewed
//   Add a small, steady grey light inside the picture, after the grille.
//   This keeps picture black slightly above the panel's fully off black.
// why: reviewed
//   It accompanied decay for the less clinical look. The chosen value is
//   0.2 nits because zero let lines show in full dark
//   ([design notes](../DESIGN.md)).
// where: reviewed
//   [black_lift.glsl](../beamplay/shaders/black_lift.glsl): `physical_nits`; key `black_lift`.
//   `player/native_run.go`: `renderLoop.beam` sets `BlackLift`;
//   `gpu/gpu.go`: `refreshParameters` packs it.
// run: reviewed
//   `black_lift = 0.2`, as in the default shaders; 0 disables it.
//   The recorded comparison concerns full-dark parts of the picture.
// check: draft
//   `gpu/soft_test.go`: `TestOffscreenBlackLiftAddsSteadyNits` and
//   `TestOffscreenBlackLiftOnlyInsidePicture`. Picture blacks lift; bars stay off.
//
//   GPU required (offscreen):
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/gpu -run '^(TestOffscreenBlackLiftAddsSteadyNits|TestOffscreenBlackLiftOnlyInsidePicture)$'
//   ```
// unknown: reviewed
//   The design notes record 0.5 as unevaluated when 0.2 was chosen; it does not establish
//   an optimum across other panels or sources.
// stage: native
// order: 80
// entries:
// borrowed: U_PEAK_NITS U_SLOT_NITS
// reference: beamref:PictureLight
// test: gpu:TestBlackLiftAfterMaskReference
// exception: Helper functions retain their original signatures; no independent dispatch. physical_nits also adds halo and clamps; its finite arithmetic and statement order stay intact. Cross-feature inputs are retained to preserve the existing functions.
// end-beamplay-feature
