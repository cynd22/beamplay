# Finding a short scene to look at

`beamplay/tools/find_scenes.py` searches your own videos for passages that
might answer a picture or sound question. It opens no window and plays no
sound. Its numbers narrow the search; they cannot say which decay or colour
setting looks best.

From the repository root, for example:

```sh
nice -n 19 python3 beamplay/tools/find_scenes.py '/path/to/film.mkv' \
  --kinds dark-pan,dark-still,saturated-pan,dialogue,bright-motion \
  --top 2 --json scenes.json --cut /tmp/beamplay-scenes
```

Python's standard library and the `ffmpeg`/`ffprobe` binaries are enough.
Give one or more files, or FFmpeg URLs such as `sftp://host/path/film.mkv`.
URLs pass unchanged to FFmpeg; its build and authentication must support
the protocol. Folders are not scanned. Omit `--cut` to produce only the
short table, commands and JSON. Output files are never overwritten; use a
new JSON filename on the next run. Source files are only read.

The results are ranked **within each kind**, across all inputs, with
at most `--top` different detected shots per kind. Qualifying windows in a
shot become one passage (`passage_start` and `passage_end` in JSON schema
version 2); `start`
and `duration` identify its best four-second stretch. These bounds describe
qualifying evidence, not necessarily the entire shot. Scores within 10% of
the current best favour time separation from already chosen results. The
table uses the filename and `h:mm:ss` beside seconds. It prints the numbers
that mattered, and the JSON keeps more evidence, file errors, warnings, sampling settings and runtime.
A kind with no match is reported explicitly. An input or export error gives
exit status 1 while preserving results from the successful work.

Copy one printed command and run it from `beamplay/` when ready to watch.
Dark scenes use the existing [decay calibration](decay-calibration.md)
command at 96 Hz. Other scenes use `play --fullscreen --start SECONDS`.
Dialogue commands start about ten seconds **before** the line (or at zero
for an early line); the line's own time stays in the table and JSON.
The commands use absolute local paths, your configured display and SD 480.
The beam begins off; enable it with B when ready and leave with Esc.

## What the numbers mean

Brightness is weighted RGB **code value**, from 0 to 1, after conversion
to full-range RGB. It is not linear light, measured screen brightness or
nits. `mean` is the average over the active picture; `peak` is its largest
sampled value, including small highlights. `p95` is the 95th percentile
within each frame, then the largest of those percentiles across the window.
It gates darkness while permitting small lamps or reflections above 0.50.
Low-resolution sampling can miss a tiny highlight. PQ/HLG files receive an explicit HDR warning: these
are encoded relative numbers with the same heuristic thresholds, not SDR
brightness or colour measurements. Compare candidates within a source;
HDR rankings need particular care.

`edges` is the fraction of pixels with a neighbour difference above 0.025.
`smooth` is the fraction of 4×4 tiles spanning at most 0.035 in brightness.
`bright_fraction` counts pixels above both 1.4 times the frame mean and
mean + 8/255. It describes the brighter features, not just their outlines.

Motion is measured on an averaged half-size grey picture, up to 48×27.
Nine broad patches search ±3 pixels between samples. A moving patch needs
at least three codes of texture, at least a 20% improvement over no shift,
and a remaining mean error at most six codes. At least five of the nine
patches must agree exactly on a nonzero displacement; a small moving
object alone is insufficient. `coverage` is the agreeing fraction, averaged
over accepted moving intervals. `speed_pixels_s` uses these small-picture
pixels per second. `direction` is net distance divided by total distance: 1 is one
unwavering direction. `speed_cv` measures speed variation over accepted
changes, excluding held drawings. Frames whose mean absolute difference
is ≤0.001 count as near-held (`held_fraction`). Matching accumulates
against an anchor for up to two seconds until a global shift is accepted;
its actual elapsed time supplies the speed. This also allows small steps
to accumulate across pixel rounding. Cuts are checked against consecutive
frames and reset the anchor. Synthetic pans on twos and threes at a low
source rate deliberately expose repeated drawings to the sampler.

| Kind | Qualification | Ranking favours |
|---|---|---|
| dark-pan | Mean ≤0.24, p95 ≤0.50, a steady pan and 0.5–30% brighter features | Darkness, steady direction, movement in more intervals |
| dark-still | Same darkness; speed ≤0.25 pixels/s, maximum frame difference ≤0.004, smooth fraction ≥0.55 | Darkness and smooth areas |
| saturated-pan | Steady pan; ≥30% strongly saturated pixels | Saturated area, steady direction; up to twice the score when orange/red and blue each occupy ≥8% |
| dialogue | A text subtitle lasting 1–6 seconds, with ≥1 second since the preceding cue ended | A gap up to ten seconds and duration near three seconds |
| bright-motion | Steady pan; mean ≥0.33 and edge fraction ≥0.10 | Brightness, detail and steady direction |

A steady pan lasts four seconds, travels at 0.25–8 small-picture pixels/s,
has direction ≥0.90, speed variation ≤0.85 and accepted motion accounting
for ≥45% of its elapsed time. It also needs an edge fraction ≥0.003. Colour saturation
is `(largest RGB channel − smallest) / largest` ≥0.55, with the largest
channel ≥0.20. Orange/red means R≥90/255, R>1.2G, B<0.45R; blue means
B≥77/255, B>1.25R, B>1.05G. These are broad colour sectors, not colourimetry.

The score formulas are `(1−mean) × direction × motion_fraction` for dark
pans, `(1−mean) × smooth` for stills, `saturated × direction × (1+both)` for
colour (each colour fraction capped at its 8% target before multiplication),
and `mean × edges × direction` for bright motion. Dialogue uses
`min(gap,10)/10 + 1/(1+abs(duration−3))`. Scores have no common scale.

## Cuts, bars, titles and subtitles

Symmetric, flat edge strips of at least two rows/columns, at most eight
codes above black and spanning at most three codes, are excluded as bars.
The two sides may differ by two rows/columns; each search stops at one
quarter of the image. A change of crop breaks a passage. A frame change
above 0.18, or above 0.025 with motion-compensated error above 0.05, also
breaks it, so a hard cut cannot supply pan evidence.

Mostly black pictures (≥72% below 0.02), nearly uniform fields (range
<0.02), and sparse lettering on otherwise smooth fields are rejected.
The lettering rule requires edges in <45% of rows, >90% smooth tiles and
edge fraction >0.003. This rejects many credits and static title cards,
but cannot recognise their meaning. Dense scrolling credits can still
pass; a very dark room, sky or isolated object can be rejected by mistake.

For dialogue the tool converts each text subtitle track to SRT, preserving
its timings and subtracting the container's timestamp origin. Titles
containing signs, songs, karaoke or commentary (and corresponding flags)
are skipped when another nonempty text track exists. Among the remaining
tracks, the evidence score is the number of 1–6 second cues, multiplied by
their fraction of all cues and by `0.5 + 0.5 × spread`. Spread is the
fraction of ten equal film intervals containing such cues. Default, then
non-forced flags break equal-score ties. The report names the track, title,
cue counts and spread, including rejected tracks. Use `--subtitle-track N`
to choose the file's subtitle index, counting all subtitle tracks from zero.
PGS/DVD bitmap subtitles cannot provide text timings here: the report says
there is no text track. It never guesses from audio. Subtitles can contain
signs, songs or mistimed lines; a subtitle cue is only a candidate for speech.

## Export time and cost

`--cut DIR` uses input seeking and `-map 0 -c copy`: video, audio and
subtitles stay encoded as they were. Names include kind, source name,
a source-path hash and the passage time. It retains the source filename's
container extension where recognised. Cuts land on earlier keyframes, so
a clip may start early and its timestamps may shift. A dialogue export
includes the seek-back lead-in. The JSON records requested bounds, not
an exact measured cut start. The printed viewing command always seeks in
the original file. An incompatible output container is reported as an
export error; the tool does not silently drop subtitles or re-encode them.

The scanner uses CPU decoding with four decoder threads and one filter
thread. For intervals longer than 120 seconds, a keyframe-only first pass
shortlists spatially promising regions: dim with some detail, dim and
smooth, saturated, or bright and detailed. Per requested visual kind it
picks up to `max(24, 8 × top)` seeds, favouring time separation among
scores within 15%. Each seed gets ten seconds either side. A regular
20-second region every two minutes adds coverage independently of spatial
ranking; overlapping regions merge. Only the second pass, fully decoded
and sampled at three frames/s and 96×54, can establish a pan, still or cut. Coarse frames are never motion
evidence. Raw coarse frames use a temporary file; the verification pass
keeps a four-second picture window in memory.

**The shortlist can miss shots between keyframes or outside its budget.**
Disconnected verification regions also cannot prove that a cut separates
them. Their shot IDs are independent, so a sufficiently long shot can
still appear twice across a gap. `--exhaustive` decodes the entire requested
interval; intervals of at most 120 seconds automatically use this mode.
All modes still sample rather than examine every source frame.

Each scan reports its elapsed time, minutes per hour of input, and how
many seconds received full verification. Runtime depends on codec, seeking,
CPU and remote reads. Keep scans outside timing-sensitive playback and
use `nice -n 19`. `--decode-threads 1` reduces decoder concurrency.
`--start-seconds 4210 --limit-seconds 30` is a short region trial.
`--window-stats /tmp/windows.jsonl` writes per-window brightness, motion,
cut/card flags and qualifying kinds for calibration. Use a new filename.
`--timeout SECONDS` changes the 30-minute deadline per subprocess. Subtitle
extraction still demuxes every text track to its end, even with a trial
limit, but does not decode video or audio.

## Calibration (2026-11-13)

Thresholds were calibrated on one feature-length cel-animated film (1080p
HEVC with heavy grain), using pixel statistics only. They may need adjustment for live
action. In the established pan at 1:10:15–1:10:30, valid four-second
windows had mean 0.208–0.240, p95 below 0.50 and peaks above the old 0.48
limit. Around 1:10:22 specifically, mean was 0.208, p95 0.357, peak 0.643,
brighter features 14.4%, speed 3 pixels/s and patch agreement 99%.
The new mean/p95 limits admit this dim picture without treating its small
highlights as a bright field. Another, brighter pan candidate near 0:34:25
(mean 0.294, peak 0.714) remains outside the darkness gate.

The final whole-film scan took **282.1 seconds (3.40 minutes/hour)**,
versus 1,178.5 seconds before.
It found two dark pans, one dark still, two saturated pans, three dialogue
cues and two bright-motion passages with `--top 3`. The former four
adjacent results near 1:10 became one selected passage; another colour
pan is near 0:55:11. The dark pans are near 0:00:50 and 1:10:15.
The scan note records how much received full verification, so this speed
comparison includes a reduction in coverage. Candidate meanings were not
checked visually.

The old full-film run took 1,178.5 seconds (14.26 minutes/hour). A 60-second
region benchmark with area scaling took 12.7/8.2/6.2 seconds for 1/2/4
decoder threads; two-thread keyframe-only decode took 0.40 seconds. Early
fast-bilinear scaling did not improve this HEVC decode (8.4 seconds),
so area scaling stays. Skipping loop filtering or non-reference frames
was not enough to meet the speed goal and is not used.

Fast or subpixel motion, zooms, handheld shots, scene dissolves, film grain,
compression, asymmetric/grey bars and subtitles drawn into the picture can
confuse these measurements. Bright motion currently means a followable
global pan, so it can miss bright action with a still camera. Repeated
patterns can give ambiguous motion. The scanner helps find candidates;
it does not prove their suitability or alter player settings.

The tiny synthetic regression suite runs without a display or GPU:

```sh
python3 -I beamplay/tools/test_find_scenes.py
```
