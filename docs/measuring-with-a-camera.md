# Measuring decay with a camera

**This measures the light the camera recorded, not comfort.** A line in a
long exposure can show an error in averaged light. No line above the measured
noise supports an eye/timing explanation, but cannot prove it: the camera
might have hidden a weak line. Camera processing can also invent a line.

1. Prop the phone or camera firmly, or use a tripod. Darken the room. Include
   the **whole screen and a small border around it**, viewed roughly straight
   on, upright in landscape orientation. Avoid reflections. Fill most of the
   picture with the screen. The four small corner rings must be sharp and
   unobscured. Do not crop or edit the originals.

2. Lock focus, white balance, ISO and exposure. Turn off night mode, automatic
   HDR, scene enhancement and digital zoom if possible. Start with **1/4 second**
   and the lowest ISO that leaves the three dark bands distinguishable. Keep
   bright marks below clipping. RAW or a verified linear export is preferable
   if available; an ordinary JPEG is useful with more uncertainty. The analyser
   assumes sRGB for JPEG/PNG/HEIC unless told otherwise. It cannot undo a
   phone's local tone mapping or denoising.

3. When ready to watch, run the existing **field** scene from
   [Choosing phosphor decay](decay-calibration.md), with its timing log. Keep
   the tube rate at 96 Hz, or use the existing 120 Hz option. Press B when
   ready. The pattern now has four steady 3-nit corner rings, six dim squares
   near the bottom (the selected square is 3 nits, others 0.4), and its existing
   2-nit text. They add no blinking or extra test sequence. The rolling beam
   remains the same; leave with Esc whenever wanted.

4. Press **1**, let the choice settle, then take a still. Repeat for **2–6**.
   The squares identify the step; filenames and timestamps need not do so.
   A second still of each step helps identify camera bands that move between
   photographs. Keep the same camera settings and position throughout. A
   still shorter than five tube cycles (about 1/20 s at 96 Hz) is unusable for
   averaged-light conclusions. Rolling-shutter cameras with short exposures
   often show their own bands. Do not compensate by changing the monitor.

5. Copy originals to the ignored `testclips/real/decay/` directory at the repo
   root. Run from the repo root, with `ffmpeg`, `ffprobe` and NumPy installed
   (the existing telecine tool uses the same dependencies):

   ```sh
   python3 beamplay/tools/analyse_capture.py --tube-hz 96 \
     --output beamplay/logs/decay-camera.json testclips/real/decay/*.jpg
   ```

   List any mixture of supported image paths instead of the JPEG wildcard.
   JPEG/PNG/HEIC and TIFF/DNG work only if the installed FFmpeg can decode
   them. DNG requires `--transfer linear` **only after verifying the decoder
   returns linear samples**; otherwise develop it to a documented linear TIFF.
   A RAW filename alone does not establish linearity. PQ/HLG camera files are
   refused; export them with a documented linear transfer first. Use
   `--exposure 0.25` only if that really was the exposure and metadata is
   missing or wrong. The panel defaults to 3840 × 2160; change
   `--panel-width` and `--panel-rows` for another resolution. For a 120 Hz
   capture use `--tube-hz 120` throughout that separate series.

6. Read the printed answer and the matching `.txt` file. The JSON contains
   each band's relative dip/bump, width, approximate panel row and noise
   threshold. Scores average three rectified rows; the noise threshold is five
   times the background row variation, a detection rule rather than a statistical
   confidence interval. Panel rows count from the top, starting at zero. At 96 Hz the
   expected hand-offs are rows **432, 864, 1296 and 1728** on this panel;
   at 120 Hz, **1080**. Five panel refreshes cover two 96 Hz tube cycles,
   so there are four internal positions, rather than just two. A feature
   elsewhere is still reported, but needs extra caution about the camera.
   The table gives the smallest **tested** decay whose three bands are within
   noise. That is a candidate for comparison in ordinary viewing, not a
   comfort recommendation or proof that a seam is absent. Missing steps,
   changing fiducial brightness and unknown exposure reduce confidence;
   unusable and refused captures do not enter the table.

7. Optionally record a short slow-motion clip of the existing **horizontal**
   pan, keeping focus and exposure locked and the corner marks visible. Hold
   each chosen step steady for a few seconds. Do not introduce any new flashing
   pattern. Then run:

   ```sh
   python3 beamplay/tools/analyse_capture.py --scene horizontal --tube-hz 96 \
     --output beamplay/logs/decay-pan-camera.json testclips/real/decay/pan.mp4
   ```

   It reads the first 240 consecutive decoded frames, without changing their
   cadence (`--max-frames` can raise this, up to 2000). It tracks a rising
   bright edge and records a short luminance profile around it in each usable
   frame. The per-step table gives resolved second-edge amplitude relative to
   the main edge and its negative offset behind it in panel pixels. A shoulder
   without a valley is unresolved, not a second edge. Frame rate reported by
   a slow-motion file may be its playback rate, not the camera acquisition
   rate. Short exposures and rolling shutter mix with the beam; these are
   candidate camera-observed trails, not an isolated phosphor measurement.

8. Retake captures with missing marks, glare, clipped highlights, soft focus,
   changing exposure, or visible fine waves from interference with the pixel
   grid (moiré). Wrong-spaced repeated bands or a moving line between stills
   are flagged as possible camera artefacts. Detection is heuristic: a fixed
   camera artefact can escape it. Try a slightly different camera distance
   if there is moiré; keep that new distance fixed for the next full series.
   The analyser measures the middle 66% of the screen and the interiors of
   the three bands. It removes smooth shading and cannot reliably measure
   broad changes wider than about 10% of screen height. Very narrow features
   are softened by the camera and rectification; the JSON gives the row
   resolution and minimum second-edge separation. Stills are decoded up to
   4096 pixels on the long side, clips up to 1920. No detected second edge
   cannot rule out one below that spatial resolution or the noise threshold.

The synthetic checks recover an injected 8% seam to within 15 panel rows and
2.5 percentage points on the tested perspective/noise/gamma fixture. These
are test tolerances, **not error bars promised for a real camera**. Lens
distortion, camera tone mapping and temporal processing remain uncalibrated.
Keep the originals and timing log with the report so an uncertain result can
be revisited without another viewing session.
