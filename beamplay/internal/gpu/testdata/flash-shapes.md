`flash-shapes-before-extraction.rgba10.gz` contains TestFlashShapeGolden output
recorded from the shader before it was split into files or flash_light was
extracted. Its first commit also preserves the original function tokens,
checked against 578a731 (a commit in the unpublished development history).
The gzip payload starts with three text lines (format/dimensions/count, GPU,
driver), then all 2016 cases' RGBA10 components as little-endian uint16 values, without hashes or
sampling. The nested-loop order and inputs are in flash_golden_test.go.

Only that pre-extraction recording used BEAMPLAY_RECORD_FLASH_GOLDEN=1.
Later changes must compare against it unchanged. A driver change requires
new baseline evidence on the original code, never blessing changed output
from the code under test.
