# Evidence for 2026-11-12-lottes-fade.md

The Lottes shader itself (Shadertoy MXdyzS) is **not** here: it could not be
retrieved (see the report, section "What I could not reach").

- [The TestUFO CRT shader](https://testufo.com/ufos/__crt.js) was observed
  in the `_shaderCRT` string on 2026-11-12 (decoded sha256 `4243ac73…1105e`).
  It computes interval overlaps without a leading-edge fade; `leadingEdge`
  names the current cycle's overlap. Its comment says both edges smear
  equally. No licence header was visible in that shader string; the
  surrounding script is minified site code. This note records observations
  and a source link rather than redistributing the shader.
- The upstream GitHub shader is not copied again: `beamplay/testdata/upstream/crt-simulator.reference.glsl`
  is byte-identical (after CRLF normalisation) to
  `crt-simulator.glsl` at upstream commit `734786a6` (2025-12-30), checked
  2026-11-12. It carries the MIT header.
- `worked-example.py` / `worked-example.out.txt`: the numbers in section 2
  of the report. Pure Python, no repo code; `python3 -I worked-example.py`.
  The "lead" shape in it is a **reconstruction**, not Lottes's code.
