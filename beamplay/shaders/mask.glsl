// Mask and aperture grille
// Idea: Attach coloured stripes, slots or dots to panel pixels to imitate tube phosphors.
// Why: The Trinitron target led to grille and mask choices beyond the original magenta/green pattern.
// Settings: `mask_type`, size and strength keys choose the pattern; `mask_cut` controls its dark strength.
// Turn it on: Enable `mask` and choose `mg`, `rgb`, `slot` or `dot`.
// Proof: GPU tests check mask patterns, displayed-field strength and fixed panel alignment.
// Not known: The size comparison and seam behaviour outside the default equal-strength case remain open.

// SPDX-License-Identifier: GPL-2.0-or-later
// Type 0 is adapted from mask 5 of CRT Guest Advanced (NTSC), as ported in
// mpv-retro-shaders: alternating magenta / green whole pixels.
//   Copyright (c) 2023, The mpv-retro-shaders Contributors
//   Copyright (c) 2019-2022 guest(r) and Dr. Venom
//   Copyright (c) 2018-2023 guest(r)
// Licence text: LICENSES/GPL-2.0-or-later.txt. See THIRD-PARTY.md.
// Types 1-3 are our own integer tiles. All are surface locked, pure ALU.
// U_MASK_* names cover size, highlight/dark strength, enabled and tile geometry.
// Strength always follows the field image. Layout: internal/crt/features.go.
// internal/look.MaskPattern is the CPU mirror (budget transmission, tests).
vec3 mask_pattern(ivec2 pos) {
    int type = int(U_MASK_TYPE+0.5);
    if (type == 0) {
#ifndef BP_LEGACY_BEAM
        if (U_MASK_SIZE != floor(U_MASK_SIZE)) {
            // Integrate the magenta portion of [x,x+1), including a tile wrap.
            float period = 2.0*U_MASK_SIZE;
            float left = mod(float(pos.x),period);
            float right = left+1.0;
            float mg = min(right,U_MASK_SIZE)-min(left,U_MASK_SIZE)+max(right-period,0.0);
            return vec3(mg,1.0-mg,mg);
        }
#endif // BP_LEGACY_BEAM
        // Pixel centre: x/size can round just below a whole number on the
        // GPU (x=3, size 3 gave column 0: a 4 px first stripe, 1 px phase).
        float column = floor((float(pos.x)+0.5)/U_MASK_SIZE);
        return mod(column,2.0)<1.0 ? vec3(1,0,1) : vec3(0,1,0);
    }
    int stripe = max(int(U_MASK_STRIPE+0.5),1);
    int cell = max(int(U_MASK_CELL+0.5),2);
    int pitch = 3*stripe;
    int x = pos.x;
    bool bar = false;
    if (type == 2) {
        // Slot mask: a dark row every cell rows, staggered by half a cell on
        // alternate triads (bricks).
        int y = pos.y + (((x/pitch)&1)==1 ? cell/2 : 0);
        bar = y%cell == cell-1;
    } else if (type == 3) {
        // Dot (shadow) mask: rows of triads, alternate rows shifted by half
        // a triad, a dark row between rows.
        int row = pos.y/cell;
        if ((row&1)==1) x += pitch/2;
        bar = pos.y%cell == cell-1;
    }
    if (bar) return vec3(0);
    int phase = (x/stripe)%3;
    return phase==0 ? vec3(1,0,0) : (phase==1 ? vec3(0,1,0) : vec3(0,0,1));
}
// Mean of mask_pattern per channel over a whole tile (every type passes the
// same share of each channel): what look.MaskTransmission averages.
float mask_pattern_mean() {
    int type = int(U_MASK_TYPE+0.5);
    if (type == 0) return 0.5;
    if (type == 1) return 1.0/3.0;
    float cell = float(max(int(U_MASK_CELL+0.5),2));
    return (cell-1.0)/(3.0*cell);
}
vec3 grille_of(vec3 mask, vec3 picture) {
    float brightness = clamp(max(picture.r,max(picture.g,picture.b)),0.0,1.0);
    return clamp(mix(mix(vec3(1),mask,U_MASK_CUT),mix(vec3(1),mask,U_MASK_STRENGTH),brightness),0.0,1.0);
}
vec3 grille(ivec2 pos, vec3 picture) {
    return grille_of(mask_pattern(pos), picture);
}

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 14
// part: 1
// keys: mask mask_size mask_strength mask_cut mask_type mask_stripe mask_cell
// uniform: name=MaskSize glsl=U_MASK_SIZE pass=beam slot=8 width=1 host_only=false
// uniform: name=MaskStrength glsl=U_MASK_STRENGTH pass=beam slot=9 width=1 host_only=false
// uniform: name=MaskCut glsl=U_MASK_CUT pass=beam slot=10 width=1 host_only=false
// uniform: name=MaskEnabled glsl=U_MASK_ENABLED pass=beam slot=11 width=1 host_only=false
// uniform: name=MaskType glsl=U_MASK_TYPE pass=beam slot=28 width=1 host_only=false
// uniform: name=MaskStripe glsl=U_MASK_STRIPE pass=beam slot=29 width=1 host_only=false
// uniform: name=MaskCell glsl=U_MASK_CELL pass=beam slot=30 width=1 host_only=false
// uses:
// precedence:
// idea: draft
//   A fixed pattern of coloured stripes, slots or dots imitates the tube's
//   phosphor layout. The pattern stays attached to panel pixels.
// why: draft
//   The target is a Trinitron picture; RGB, slot and dot families extend the
//   original magenta/green approximation
//   ([BUILD_SPEC §4.4](../BUILD_SPEC.md); [shader design §5](../reviews/crt-shader-design-2026-11.md)).
// where: draft
//   [mask.glsl](../beamplay/shaders/mask.glsl): `mask_pattern`, `grille_of`;
//   [beam_output.glsl](../beamplay/shaders/beam_output.glsl): `beamplay`. Keys `mask`, `mask_type`,
//   `mask_size`, `mask_strength`, `mask_cut`, `mask_stripe`, `mask_cell`;
//   `player/plan/plan.go`: `PlanMask`; `player/native_run.go`: `renderLoop.mask`; `look.MaskGeometry`.
// run: draft
//   Choose `mg`, `rgb`, `slot` or `dot`; `mask_cut = -1` inherits highlight strength.
//   The design review uses white-heavy scenes, viewed both close and normally.
// check: draft
//   `gpu/look_test.go`: `TestMaskTypesMatchMirrorAndBudgetTransmission`;
//   `gpu/mask_field_test.go`: `TestMaskFollowsDisplayedField`.
//   `gpu/wrapper_output_test.go`: `TestSurfaceMaskRemainsFixedWhenPictureFitChanges`.
//
//   GPU required (offscreen):
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/gpu -run '^(TestMaskTypesMatchMirrorAndBudgetTransmission|TestMaskFollowsDisplayedField|TestSurfaceMaskRemainsFixedWhenPictureFitChanges)$'
//   ```
// unknown: draft
//   The size-3 versus size-2 grille comparison remains open.
//   The adversarial seam review limits its no-mask-seam conclusion to equal
//   highlight/dark strengths in the default preset, not every moving-picture case.
// stage: native
// order: 10
// entries:
// borrowed:
// reference: look:MaskPattern
// test: gpu:TestMaskTypesMatchMirrorAndBudgetTransmission
// exception: "Helper functions retain their original signatures; no independent dispatch. "
// end-beamplay-feature
