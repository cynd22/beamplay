# Player control boundary

Nothing changes on screen or in sound. This package owns the JSON types and
codecs shared with the library UI. The parent `player` package still owns the
socket, connection goroutines, command execution and all mutable player state.
There are no GPU, presenter, socket or goroutine dependencies here. Its only
project dependency is the pure config package's ordered source-key list.

`compat_test.go` checks 72 cases recorded before this package was split off: all 16 shared UI event samples, two encoding failures, and 54
request inputs (all 19 commands, omitted/full fields, unknown fields, nulls,
raw IDs and malformed JSON/types). Expected bytes and error strings have no
recording mode. Go's decoder names types in errors, so `DecodeRequest` keeps
the original request name in those errors. The shared UI JSON files are
unchanged; `TestControlProtocolFixtures` moved here with the original checks.

## Actions within one poll

The socket loop applies immediate commands in arrival order (up to 32 messages,
including connect/disconnect), then consumes load/look reports and forwards
input. If a UI remains connected, built-in keys are suppressed; window close
and raw audio-device events survive. Disconnect restores built-in keys.

After normal model events, fullscreen and auto-beam handling, the started
player handles A/B keys, then named actions: `selectPreset`, `selectDecay`,
`applyTune`, followed by redraw and the quit check. Keyboard digits/tune codes
are translated to these actions only in `keys.go`; socket requests construct
them directly. An explicit-path shader save remains immediate, before any
queued preset/tune action. A quit in the same poll still allows those deferred
actions to run, as before.

Batching deliberately keeps the previous bitwise-OR rule for each kind of
socket intent (not last-request-wins). For example, preset indices 0 and 1
in one poll become preset number 3; tune codes 1 and 2 become code 3. The last
keyboard digit/code still wins among keyboard events before it joins that
batch. Fixing these unusual rules would be a separate behaviour change.

## Every request, before and after

All validation, replies, clamps and asynchronous completion points are kept.

| Request | Before | Now |
|---|---|---|
| `seek` | Immediate `controlSeek`; refused in A/B | Same |
| `chapter` | Compute chapter target, then `controlSeek` | Same |
| `sub_track` | Parse selection, call subtitle switcher | Same |
| `audio_track` | Validate index, call audio switcher | Same |
| `pause` | Set/toggle `Safety.Paused` | Same |
| `volume` | Clamp and set model volume; audio gain follows | Same |
| `mute` | Set/toggle model mute; audio gain follows | Same |
| `audio_offset_base` | Rebase the named device's audio offset | Same |
| `audio_offset` | Nudge audio owner, clamped to ±10 s | Same |
| `beam` | Invoke the B gate immediately; stop auto-beam | Same |
| `preset` | Return shifted key bits, OR them for the poll, decode in `compareStep` (also reaches decay selection) | Return a preset intent, merge the batch, call `selectPreset` and `selectDecay` |
| `tune` code/reset/save without path | Return shifted tune bits, OR them for the poll, decode in `tuneStep` | Return a tune intent, merge the batch, call `applyTune` |
| `tune` save with path | Immediately save the current effective shader and reply with path | Same |
| `cursor` | Immediately call cursor visibility capability | Same |
| `fullscreen` | Ask the fullscreen state machine; request status | Same |
| `status` | Mark status for publication after this poll | Same |
| `quit` | Set the safety quit flag | Same |
| `load` | Loop starts asynchronous load; reply on open, event on swap | Same |
| `look` | Loop starts asynchronous look preparation and adoption | Same |
| `source` | Loop prepares/queues source layer through the look path | Same |
| Missing/unknown command | Error reply, no action | Same |
