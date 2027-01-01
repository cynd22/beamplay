// DVD tube geometry and black bars
// Idea: Fit the picture onto a DVD-shaped tube and keep surrounding bars fully black.
// Why: Every source is treated as a DVD with completely black OLED letterboxing.
// Settings: `tube_lines`, `tube_samples` and `scanline_fit` control tube geometry.
// Turn it on: Choose SD 480 or PAL 576 for the desired tube line count.
// Proof: Player and GPU tests check tube fitting, PAL resampling and zero output in bars.
// Not known: The shader choice does not establish the source mastering resolution.

// U_BLACK_LIFT = black lift (nits): steady light like CRT glass, added after the mask,
// only inside U_PICTURE_* (left, top, right, bottom; empty = all).
// Halation (halo.glsl) is added there too, inside the same frame. Outside it
// (letterbox/pillarbox bars inside the tube and the panel around it) the
// output is PQ code 0 exactly (OLED): no lift, halo, diffusion, beam
// spread or decay tail, and no dither.
bool inside_picture(ivec2 pos) {
    vec2 q = vec2(pos) + 0.5;
    return U_PICTURE_RIGHT <= U_PICTURE_LEFT || (q.x >= U_PICTURE_LEFT && q.x < U_PICTURE_RIGHT && q.y >= U_PICTURE_TOP && q.y < U_PICTURE_BOTTOM);
}

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 10
// part: 1
// keys: tube_lines tube_samples scanline_fit
// uniform: name=PictureLeft glsl=U_PICTURE_LEFT pass=beam slot=20 width=1 host_only=false
// uniform: name=PictureTop glsl=U_PICTURE_TOP pass=beam slot=21 width=1 host_only=false
// uniform: name=PictureRight glsl=U_PICTURE_RIGHT pass=beam slot=22 width=1 host_only=false
// uniform: name=PictureBottom glsl=U_PICTURE_BOTTOM pass=beam slot=23 width=1 host_only=false
// uniform: name=SLTop glsl=U_SL_TOP pass=scanline slot=0 width=1 host_only=false
// uniform: name=SLWidth glsl=U_SL_WIDTH pass=scanline slot=4 width=1 host_only=false
// uniform: name=SLLeft glsl=U_SL_LEFT pass=scanline slot=5 width=1 host_only=false
// uniform: name=SLClipLeft glsl=U_SL_CLIP_LEFT pass=scanline slot=8 width=1 host_only=false
// uniform: name=SLClipTop glsl=U_SL_CLIP_TOP pass=scanline slot=9 width=1 host_only=false
// uniform: name=SLClipRight glsl=U_SL_CLIP_RIGHT pass=scanline slot=10 width=1 host_only=false
// uniform: name=SLClipBottom glsl=U_SL_CLIP_BOTTOM pass=scanline slot=11 width=1 host_only=false
// uses: SLLines SLPitch
// precedence:
// idea: draft
//   Put the picture on a 4:3 or 16:9 DVD tube with 480 or 576 lines and normally
//   720 samples across. Any surrounding bars are exact zero output.
// why: reviewed
//   Every source is treated as DVD, and OLED letterboxing stays completely
//   black ([design notes](../DESIGN.md)); SD had been HD-wide horizontally.
// where: draft
//   [scanline.glsl](../beamplay/shaders/scanline.glsl): `scanline`;
//   [picture_frame.glsl](../beamplay/shaders/picture_frame.glsl): `inside_picture`;
//   [output.glsl](../beamplay/shaders/output.glsl): `output_code`.
//   Keys `tube_lines`, `tube_samples`, `scanline_fit`; `player/native.go`:
//   `plan.BuildVariant`, `plan.PictureSetup.PictureFrame`; `signal.TubeWindow`; `gpu.ScanlineSpot`.
// run: reviewed
//   Choose SD 480 or PAL 576. Scope film exposes letterboxing; a 480-line file
//   through PAL 576 exercises the chosen upsample.
// check: draft
//   `player/plan/plan_test.go`: `TestDVDTube`; `picture/tube_test.go`: `TestDVDTubeBarsArePQZero`;
//   `picture/pal_resample_test.go`: `TestPALTubeResamplesNTSCFrame`.
//   Bars must get no lift, glow, tail or dither (DESIGN.md).
//
//   GPU required (offscreen):
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/player -run '^(TestDVDTube|TestDVDTubeBarsArePQZero|TestPALTubeResamplesNTSCFrame)$'
//   ```
// unknown: reviewed
//   Automatic tube-line detection is deliberately parked.
//   The viewer chooses 480/576; the code does not establish the original mastering resolution.
// stage: native
// order: 70
// entries:
// borrowed:
// reference: signal:TubeWindow
// test: gpu:TestOffscreenBlackLiftOnlyInsidePicture
// exception: Helper functions retain their original signatures; no independent dispatch. The scanline dispatch retains its geometry checks.
// end-beamplay-feature
