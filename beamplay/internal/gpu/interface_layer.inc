// Included after bp_gpu is defined. Warm-up and the upload worker call this setter.
// The body uses the original output/PQ code outside the panel. Inside, an
// opaque UI pixel is independent of phase, dither, picture and mask. RGBA
// is premultiplied in code space; cap white to a whole safe 10-bit step.
static const char bp_interface_body[] =
    BP_BEAM_BODY
    "ivec2 pixel=ivec2(gl_FragCoord.xy), size=textureSize(interface_tex,0);"
    "vec4 ui=vec4(0);"
    "if (ui_regions[0].w+ui_regions[1].w+ui_regions[2].w==0.0) {"
    "    ivec2 at=pixel-(textureSize(tex0,0)-size);"
    "    if (all(greaterThanEqual(at,ivec2(0))) && all(lessThan(at,size)))"
    "        ui=texelFetch(interface_tex,at,0);"
    "} else {"
    "    int y=0;"
    "    for (int i=0;i<3;i++) {"
    "        ivec4 r=ivec4(ui_regions[i]);"
    "        ivec2 at=pixel-r.xy;"
    "        if (all(greaterThanEqual(at,ivec2(0))) && all(lessThan(at,r.zw))) {"
    "            vec4 layer=texelFetch(interface_tex,at+ivec2(0,y),0);"
    "            ui=ui*(1.0-layer.a)+layer;"
    "        }"
    "        y+=r.w;"
    "    }"
    "}"
    // Same outlined arrow as the settings form, in whole output pixels.
    "ivec2 c=pixel-ivec2(ui_cursor.xy); int unit=int(ui_cursor.z);"
    "int n=12*unit, rim=max(1,unit/2);"
    "if (unit>0 && c.y>=-rim && c.y<n+rim && c.x>=-rim && c.x<n+rim) {"
    "    int d=clamp(c.y,0,n-1), end=min(d*2/3,n-d);"
    "    if (c.x<=end+rim) {"
    "        bool ink=c.y>=0 && c.y<n && c.x>=0 && c.x<=end;"
    "        ui=vec4((ink ? vec3(242,230,210) : vec3(13,11,8))/255.0,1);"
    "    }"
    "}"
    "if (ui.a>0.0) {"
    "    float nits=min(80.0,BP_HEADROOM*U_PEAK_NITS);"
    "    if (U_ABSOLUTE_PQ<0.5) nits*=203.0/U_REFERENCE_NITS;"
    "    float white=max(0.0,floor(pq_encode(vec3(nits)).r*1023.0-0.0001)/1023.0);"
    "    color.rgb=color.rgb*(1.0-ui.a)+min(ui.rgb,vec3(ui.a))*white;"
    "}";

void bp_set_interface_cursor(bp_gpu *g, int x, int y, int scale) {
    BP_OBJECT_GUARD;
    g->interface_cursor[0] = x;
    g->interface_cursor[1] = y;
    g->interface_cursor[2] = scale;
}

int bp_set_interface(bp_gpu *g, int w, int h, const uint8_t *rgba, const float *regions) {
    BP_OBJECT_GUARD;
    if (bp_gpu_failed(g))
        return 0;
    pl_tex next = g->interface_image;
    if (rgba) {
        if (w <= 0 || h <= 0 || (size_t)w > SIZE_MAX / 4 / (size_t)h)
            return 0;
        if (!next || next->params.w != w || next->params.h != h) {
            pl_fmt fmt = pl_find_named_fmt(g->gpu, "rgba8");
            if (!fmt || !(fmt->caps & PL_FMT_CAP_SAMPLEABLE))
                return 0;
            next = pl_tex_create(g->gpu, pl_tex_params(.w = w, .h = h, .format = fmt,
                                                       .sampleable = true, .host_writable = true));
            if (!next)
                return 0;
        }
        if (!bp_stage_upload(g, &g->interface_staging, rgba, (size_t)w * h * 4,
                             (struct pl_tex_transfer_params){.tex = next})) {
            if (next != g->interface_image)
                pl_tex_destroy(g->gpu, &next);
            return 0;
        }
    } else {
        next = NULL;
        pl_buf_destroy(g->gpu, &g->interface_staging);
    }
    if (next != g->interface_image) {
        pl_tex_destroy(g->gpu, &g->interface_image);
        g->interface_image = next;
    }
    struct bp_refresh_pass *pass = &g->pass[0];
    pass->descriptors[0] =
        (struct pl_shader_desc){.desc = {.name = "interface_tex", .type = PL_DESC_SAMPLED_TEX},
                                .binding = {.object = next, .sample_mode = PL_TEX_SAMPLE_NEAREST}};
    if (next) {
        memcpy(g->interface_regions, regions, sizeof(g->interface_regions));
        pass->variables[11] = (struct pl_shader_var){
            .var = {.name = "ui_regions", .type = PL_VAR_FLOAT, .dim_v = 4, .dim_m = 1, .dim_a = 3},
            .data = g->interface_regions, .dynamic = true};
        pass->variables[10] = (struct pl_shader_var){
            .var = pl_var_vec3("ui_cursor"), .data = g->interface_cursor, .dynamic = true};
    } else {
        g->interface_cursor[2] = 0;
    }
    pass->num_variables = next ? 12 : 10;
    pass->first = next ? 0 : 1;
    pass->body = next ? bp_interface_body : BP_BEAM_BODY;
    return 1;
}
