# presets/suggested.toml format

Ranked list of suggested presets ("shaders" in the UI), best first. The UI shows
every entry under Shaders ▸ Suggested (#1-9 with the number keys, the rest under
More suggested) and starts with the first one when the user has no config.toml and
hasn't picked a preset.

```toml
[[suggested]]
path = "trinitron-tv.toml"        # relative to beamplay/presets/
title = "Trinitron TV"            # short UI label
why = "one line: what it looks like / what it suits"
# later: media = ["sd", "hd"], min_height, max_height, ... (not used yet)
```
