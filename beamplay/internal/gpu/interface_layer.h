// A refresh already assembles the descriptors for its picture history. Slot
// zero is reserved for an optional interface image. Changing visibility
// selects the body and the slice of descriptors together under the GPU lock.
struct bp_refresh_pass {
    const char *body;
    struct pl_shader_desc descriptors[8];
    struct pl_shader_var variables[12];
    int num_variables;
    int first;
};
#define BP_BEAM_BODY "color=beamplay(ivec2(gl_FragCoord.xy));"
