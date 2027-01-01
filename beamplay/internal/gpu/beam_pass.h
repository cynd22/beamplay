// Private implementation included by shim.c after bp_alias_variant. Reuse the
// compiled beam pass; libplacebo still owns all resource synchronization.
// Each context caches at most one target format for each bounded program and
// history pattern, with separate visible and hidden interface passes. Other
// formats keep the ordinary dispatch path.
struct bp_beam_pass {
    pl_pass pass;
    pl_buf vertices;
    int indices[6];
    int count;
};
struct bp_visible_beam_params {
    bp_params beam;
    float cursor[4]; // std430 vec3 followed by vec4-aligned regions
    float regions[3][4];
};
static bp_beam_pass *bp_beam_pass_create(bp_gpu *g, bp_texture *target, int variant, int program,
                                         bool visible) {
    size_t push_size = visible ? sizeof(struct bp_visible_beam_params) : sizeof(bp_params);
    if (!g || !target || variant < 0 || variant > 4 || program < 0 || program > 2 ||
        g->gpu->limits.max_pushc_size < push_size)
        return NULL;
    bp_beam_pass *p = calloc(1, sizeof(*p));
    if (!p)
        return NULL;
    const char *header = program ? g->special_header[program - 1][variant] : g->header[variant];
    if (!header) {
        free(p);
        return NULL;
    }
    const char *names[] = {"tex0", "tex1", "tex2", "halo0", "halo1", "halo2"};
    const int aliases[5][3] = {{0, 1, 2}, {0, 0, 2}, {0, 1, 0}, {0, 1, 1}, {0, 0, 0}};
    size_t capacity = strlen(header) + (visible ? sizeof(bp_interface_body) : 0) + 4096;
    char *source = malloc(capacity);
    if (!source) {
        free(p);
        return NULL;
    }
    size_t used = snprintf(
        source, capacity,
        "#version 450\nlayout(location=0) out vec4 out_color;\n"
        "layout(push_constant, std430) uniform Params {\n"
        "vec4 p0;vec4 p1;vec4 p2;vec4 p3;vec4 p4;vec4 p5;vec4 p6;vec4 p7;vec4 p8;vec4 p9;\n%s};\n",
        visible ? "vec3 ui_cursor;vec4 ui_regions[3];\n" : "");
    struct pl_desc desc[7] = {0};
    for (int i = 0; i < 6; i++) {
        if (aliases[variant][i % 3] != i % 3)
            continue;
        int n = p->count++;
        p->indices[n] = i;
        desc[n] = (struct pl_desc){.name = names[i], .type = PL_DESC_SAMPLED_TEX, .binding = n};
        used += snprintf(source + used, capacity - used,
                         "layout(set=0,binding=%d) uniform sampler2D %s;\n", n, names[i]);
    }
    int num_desc = p->count;
    if (visible) {
        desc[num_desc] = (struct pl_desc){
            .name = "interface_tex", .type = PL_DESC_SAMPLED_TEX, .binding = num_desc};
        snprintf(source + used, capacity - used,
                 "layout(set=0,binding=%d) uniform sampler2D interface_tex;\n"
                 "%s\nvoid main(){vec4 color;%s out_color=color;}\n",
                 num_desc, header, bp_interface_body);
        num_desc++;
    } else {
        snprintf(source + used, capacity - used,
                 "%s\nvoid main(){out_color=beamplay(ivec2(gl_FragCoord.xy));}\n", header);
    }
    const char *vertex = "#version 450\nvoid main(){\n"
                         "vec2 p=vec2((gl_VertexIndex<<1)&2,gl_VertexIndex&2);\n"
                         "gl_Position=vec4(p*2.0-1.0,0.0,1.0);}\n";
    p->pass = pl_pass_create(
        g->gpu,
        pl_pass_params(.type = PL_PASS_RASTER, .descriptors = desc, .num_descriptors = num_desc,
                       .push_constants_size = push_size, .glsl_shader = source,
                       .vertex_type = PL_PRIM_TRIANGLE_LIST, .vertex_stride = sizeof(float),
                       .vertex_shader = vertex, .target_format = target->tex->params.format));
    free(source);
    if (!p->pass) {
        free(p);
        return NULL;
    }
    // VertexIndex supplies positions, but libplacebo requires a nonempty
    // vertex stream. Keep it immutable instead of uploading it every refresh.
    const float vertices[3] = {0};
    p->vertices = pl_buf_create(g->gpu, pl_buf_params(.size = sizeof(vertices), .drawable = true,
                                                      .initial_data = vertices));
    if (!p->vertices) {
        pl_pass_destroy(g->gpu, &p->pass);
        free(p);
        return NULL;
    }
    return p;
}
static void bp_beam_pass_destroy(bp_gpu *g, bp_beam_pass *p) {
    if (p) {
        pl_pass_destroy(g->gpu, &p->pass);
        pl_buf_destroy(g->gpu, &p->vertices);
        free(p);
    }
}
static void bp_beam_pass_run(bp_gpu *g, bp_beam_pass *p, pl_tex target, pl_tex objects[6],
                             bp_params *params, bool visible, const float *regions) {
    struct pl_desc_binding binding[7];
    for (int i = 0; i < p->count; i++) {
        int index = p->indices[i];
        binding[i] = (struct pl_desc_binding){.object = objects[index],
                                              .address_mode = PL_TEX_ADDRESS_CLAMP,
                                              .sample_mode = index >= 3 ? PL_TEX_SAMPLE_LINEAR
                                                                        : PL_TEX_SAMPLE_NEAREST};
    }
    void *push = params;
    struct bp_visible_beam_params visible_params;
    if (visible) {
        binding[p->count] = g->pass[0].descriptors[0].binding;
        visible_params.beam = *params;
        memcpy(visible_params.cursor, g->interface_cursor, sizeof(g->interface_cursor));
        visible_params.cursor[3] = 0.0f;
        memcpy(visible_params.regions, regions, sizeof(visible_params.regions));
        push = &visible_params;
    }
    pl_pass_run(g->gpu,
                pl_pass_run_params(.pass = p->pass, .desc_bindings = binding,
                                   .push_constants = push, .timer = g->timer, .target = target,
                                   .vertex_count = 3, .vertex_buf = p->vertices));
}
