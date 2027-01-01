"""Stand-in for `beamplay play --control SOCK [flags] FILE` speaking PROTOCOL.md.

Behaviour via environment (the test sets these before spawning):
  FAKE_MODE      normal | eof | delay | refuse | drop | crash
  FAKE_DURATION  seconds (default 100)
  FAKE_SPEED     media seconds per real second (default 1)
  FAKE_LOG       file to append every received command to (JSON lines)
  FAKE_CHAPTERS  JSON list of {start, title} sent in hello/loaded (absent = no chapters)
  FAKE_ARGV_LOG  file to append this run's argv to (one JSON list per line)
  FAKE_STATUS    JSON object merged into every status
  FAKE_AUDIO_DEVICE  status audio_device (default "Fake speakers")
  FAKE_AUDIO_BASE    status audio_offset_base: the device's own offset
                 (default --audio-offset-seconds, else 0); audio_offset starts
                 at it plus --audio-offset-extra
  FAKE_OLD       1 = an old player: `load`, `audio_track`, `sub_track` reply
                 "unsupported", `chapter` and `fullscreen` are unknown, status has
                 no track or fullscreen fields
  FAKE_LOAD_REFUSE  error text: `load` replies ok=false with it (e.g. a different
                 frame rate); the old file keeps playing
  FAKE_LOAD_DURATION  duration of loaded files (default FAKE_DURATION)
  FAKE_LOAD_DROP  1 = silently discard load commands (a reply timeout test)
  FAKE_LOOK_RESTART  keys text: `look` replies ok=false "needs restart: <keys>"
                 (otherwise `look` switches and status `look` is the path)
  FAKE_BEAM_READY  seconds after start when status `beam_ready` turns true
                 (then `beam` is accepted); absent = never (no hardware timing)
  FAKE_SAVE_DELAY  seconds the `tune` save reply waits (default 0)
  FAKE_LOOK_DROP  seconds: a `look` switch turns the beam off and makes
                 `beam_ready` false that long (beam_reason "warming up hardware
                 feedback"), like a re-plan the clock requalifies after
  FAKE_SHADER_SOURCE  JSON object: source keys the shader sets (status
                 `source` shows them where the source layer sets nothing)
  FAKE_DEBAND_ERROR  status source.deband_error while deband is on
  FAKE_SOURCE_BUSY  count: the first N `source` commands reply ok=false
                 "source: a load is in progress" (a retry test)
  FAKE_DROP_AT   seconds after start: a missed-present burst during plain
                 playback (beam off, beam_reason "missed present burst: beam
                 disabled"; beam_ready stays true)

It writes a few `event=...` lines to stderr (start, look, drops), like the
real player's log lines.

`--look PATH` starts with that shader (status `look` = PATH). `--source
k=v,...` starts with that source layer; the `source` command changes it
(null drops a key; bad values reply ok=false like the player's). `tune` codes
1-16 step status `tune` (exact values) and make `tuned` true; `tune` reset
clears it. `tune` action save with `path` writes a file there ("# name: N"
first if `name` is given, then the look keys) and replies ok with the path.

Like the real player, track commands succeed by default and status carries
`audio_track` / `sub_track` (null = off). `--start S` starts at S.
`fullscreen` on=false pauses, turns the beam off and status says
`fullscreen: false`; on=true sets it back and stays paused.

Test-only command: {"cmd": "fake_input", "event": {...}} sends the event back as
if it were a forwarded key/mouse event, e.g. {"ev": "mouse", "kind": "down",
"button": 3, "x": 700, "y": 400}.
"""

import json
import os
import select
import socket
import sys
import time


def _reply(cmd, ok=True, error=None):
    r = {"ev": "reply", "ok": ok}
    if "id" in cmd:
        r["id"] = cmd["id"]
    if error is not None:
        r["error"] = error
    return r


def main(argv):
    if not argv or argv[0] != "play":
        print("fake: only play is supported", file=sys.stderr)
        return 2
    if os.environ.get("FAKE_ARGV_LOG"):
        with open(os.environ["FAKE_ARGV_LOG"], "a") as f:
            f.write(json.dumps(argv) + "\n")
    args = argv[1:]
    if "--help" in args:
        print("Usage of play:\n  -audio-offset-extra float\n  -audio-offset-seconds float\n  -audio-track int\n  -look string\n  -source string\n  -start float\n  -sub-track int",
              file=sys.stderr)
        return 2
    old = os.environ.get("FAKE_OLD") == "1"
    extra_status = json.loads(os.environ.get("FAKE_STATUS") or "{}")
    if not old:
        a = int(args[args.index("--audio-track") + 1]) if "--audio-track" in args else 0
        sub = int(args[args.index("--sub-track") + 1]) if "--sub-track" in args else 0
        if "--no-subs" in args:
            sub = None
        extra_status = {"audio_track": a, "sub_track": sub, **extra_status}
    sock_path = args[args.index("--control") + 1]
    media = args[-1]
    mode = os.environ.get("FAKE_MODE", "normal")
    duration = float(os.environ.get("FAKE_DURATION", "100"))
    speed = float(os.environ.get("FAKE_SPEED", "1"))
    log = os.environ.get("FAKE_LOG")
    chapters = json.loads(os.environ["FAKE_CHAPTERS"]) if os.environ.get("FAKE_CHAPTERS") else None
    load_refuse = os.environ.get("FAKE_LOAD_REFUSE", "")
    load_duration = float(os.environ.get("FAKE_LOAD_DURATION") or duration)
    cur = {"file": os.path.abspath(media), "duration": duration}

    if mode == "crash":
        print("event=error message=\"fake decoder exploded\"", file=sys.stderr)
        return 3
    if mode == "delay":
        time.sleep(0.6)

    srv = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    srv.bind(sock_path)
    srv.listen(4)
    state = {"position": 0.0, "paused": False, "volume": 1.0, "muted": False,
             "beam": False, "eof": False, "audio_offset": 0.0, "cursor": None,
             "fullscreen": True, "look": "", "tuned": False}
    knobs = ["beam_sigma", "beam_bloom", "beam_h_sigma", "mask_size", "mask_strength",
             "phosphor_decay", "black_lift", "white_nits", "flash_balance"]
    steps = [0.02, 0.02, 0.05, 1.0, 0.05, 0.05, 0.1, 10.0, 0.5]
    base_tune = dict(zip(knobs, [0.3, 0.1, 0.5, 3.0, 0.5, 0.2, 0.0, 110.0, 0.0]))
    tune = dict(base_tune)
    beam_ready_at = float(os.environ["FAKE_BEAM_READY"]) if os.environ.get("FAKE_BEAM_READY") else None
    save_delay = float(os.environ.get("FAKE_SAVE_DELAY") or 0)
    started = time.monotonic()
    look_drop = float(os.environ.get("FAKE_LOOK_DROP") or 0)
    drop_at = float(os.environ["FAKE_DROP_AT"]) if os.environ.get("FAKE_DROP_AT") else None
    gate = {"not_ready_until": 0.0, "reason": ""}   # requalifying; beam_reason while ready but off
    print(f"event=fake_start file={os.path.abspath(media)!r}", file=sys.stderr, flush=True)
    pending_save = []                 # (due, reply) delayed `tune` save replies
    if "--look" in args:
        state["look"] = os.path.abspath(args[args.index("--look") + 1])
    source_defaults = {"deband": False, "deband_iterations": 2, "deband_threshold": 48.0,
                       "deband_radius": 16.0, "deband_grain": 32.0, "deflicker": 0.0,
                       "deflicker_window": 0.5}
    source_defaults.update(json.loads(os.environ.get("FAKE_SHADER_SOURCE") or "{}"))
    source_layer = {}
    source_busy = [int(os.environ.get("FAKE_SOURCE_BUSY") or 0)]
    if "--source" in args:
        for pair in args[args.index("--source") + 1].split(","):
            k, v = pair.split("=", 1)
            source_layer[k] = (v == "true") if k == "deband" else float(v)
    if "--start" in args:
        state["position"] = float(args[args.index("--start") + 1])
    if "--audio-offset-seconds" in args:
        state["audio_offset"] = float(args[args.index("--audio-offset-seconds") + 1])
    audio_base = float(os.environ.get("FAKE_AUDIO_BASE") or state["audio_offset"])
    audio_device = os.environ.get("FAKE_AUDIO_DEVICE", "Fake speakers")
    state["audio_offset"] = audio_base
    if "--audio-offset-extra" in args:
        state["audio_offset"] = round(audio_base + float(args[args.index("--audio-offset-extra") + 1]), 6)
    client, buf = None, b""
    dropped = False
    last = time.monotonic()
    tick = 0.0
    quit_reason = None

    def send(obj):
        if client is not None:
            try:
                client.sendall((json.dumps(obj) + "\n").encode())
            except OSError:
                pass

    def beam_ready():
        now = time.monotonic()
        return (beam_ready_at is not None and now - started >= beam_ready_at
                and now >= gate["not_ready_until"])

    def beam_reason(ready):
        if state["beam"]:
            return ""
        if ready:
            return gate["reason"]
        if beam_ready_at is not None and time.monotonic() - started >= beam_ready_at:
            return "warming up hardware feedback"
        return "no hardware timing"

    def status():
        ready = beam_ready()
        send({"ev": "status", "position": state["position"], "duration": cur["duration"],
              "paused": state["paused"], "eof": state["eof"], "beam": state["beam"],
              "beam_ready": ready, "beam_auto": True, "beam_reason": beam_reason(ready), "fph": "5/2",
              "crt_hz": 96.0, "panel_hz": 240.0, "misses": 0, "volume": state["volume"],
              "muted": state["muted"], "audio_offset": state["audio_offset"], "preset": 0,
              "tuned": state["tuned"], "white_nits": tune["white_nits"], "message": "",
              **({} if old else {"fullscreen": state["fullscreen"], "look": state["look"],
                                 "decode": "software", "source_rate": "24000/1001",
                                 "tune": dict(tune), "audio_offset_base": audio_base,
                                 "audio_device": audio_device, "source": source_status(),
                                 "sidecar_subtitle": ""}),
              **extra_status})

    def source_status():
        eff = dict(source_defaults, **source_layer)
        return dict(eff, set=[k for k in source_defaults if k in source_layer],
                    deband_error=os.environ.get("FAKE_DEBAND_ERROR", "") if eff["deband"] else "")

    def source_cmd(cmd):
        if source_busy[0] > 0:
            source_busy[0] -= 1
            return _reply(cmd, False, "source: a load is in progress")
        given = {k: cmd[k] for k in source_defaults if k in cmd}
        if not given:
            return _reply(cmd, False, "source needs one of deband, ...")
        ranges = {"deband_iterations": (1, 4), "deband_threshold": (0, 256), "deband_radius": (1, 64),
                  "deband_grain": (0, 128), "deflicker": (0, 1), "deflicker_window": (0.1, 2)}
        for k, v in given.items():
            if v is None:
                continue
            if k == "deband" and not isinstance(v, bool):
                return _reply(cmd, False, "source: deband: bad bool")
            if k != "deband" and not (isinstance(v, (int, float)) and ranges[k][0] <= v <= ranges[k][1]):
                return _reply(cmd, False, f"source: {k} out of range")
        for k, v in given.items():
            if v is None:
                source_layer.pop(k, None)
            else:
                source_layer[k] = v
        print(f"event=source layer={json.dumps(source_layer, sort_keys=True)}", file=sys.stderr, flush=True)
        return _reply(cmd)

    def save_tune(cmd):
        path = cmd.get("path")
        if not path:
            return _reply(cmd)            # the old tune-DATE.toml behaviour (not written here)
        if not os.path.isabs(path):
            return _reply(cmd, False, "tune save: path must be absolute")
        try:
            with open(path, "w") as f:
                if cmd.get("name"):
                    f.write(f"# name: {cmd['name']}\n")
                for k in knobs:
                    f.write(f"{k} = {tune[k]:g}\n")
        except OSError as e:
            return _reply(cmd, False, f"tune save: {e}")
        r = _reply(cmd)
        r["path"] = path
        return r

    def chapter(cmd):
        starts = sorted(float(ch["start"]) for ch in (chapters or []))
        pos = state["position"]
        if not starts:
            return _reply(cmd, False, "no chapters")
        if int(cmd.get("by", 1)) > 0:
            nxt = [t for t in starts if t > pos + 0.001]
            if not nxt:
                return _reply(cmd, False, "no next chapter")
            state["position"] = nxt[0]
        else:
            inside = [t for t in starts if t <= pos]
            cs = inside[-1] if inside else 0.0
            if pos - cs > 3.0 or not inside:
                state["position"] = cs
            else:
                earlier = [t for t in starts if t < cs]
                state["position"] = earlier[-1] if earlier else 0.0
        if state["position"] < cur["duration"]:
            state["eof"] = False
        return _reply(cmd)

    def load(cmd):
        if os.environ.get("FAKE_LOAD_DROP") == "1":
            return None
        path = cmd.get("path") or ""
        if load_refuse:
            return _reply(cmd, False, load_refuse)
        if not os.path.isabs(path) or not os.path.exists(path):
            return _reply(cmd, False, f"open {path}: no such file")
        cur.update(file=path, duration=load_duration)
        state["position"] = float(cmd.get("start") or 0.0)
        state["eof"] = False
        for k in ("audio_track", "sub_track"):
            if k in cmd:
                extra_status[k] = 0 if k == "sub_track" and cmd[k] == "auto" else cmd[k]
        if "audio_offset" in cmd:
            state["audio_offset"] = float(cmd["audio_offset"])
        send(_reply(cmd))
        send({"ev": "loaded", "file": path, "duration": load_duration,
              "position": state["position"], "chapters": chapters or []})
        return None

    try:
        while quit_reason is None:
            rlist = [srv] + ([client] if client else [])
            ready, _, _ = select.select(rlist, [], [], 0.02)
            for r in ready:
                if r is srv:
                    c, _ = srv.accept()
                    if client is not None or mode == "refuse":
                        c.sendall(b'{"ev":"error","error":"another client is connected"}\n')
                        c.close()
                        continue
                    client, buf = c, b""
                    hello = {"ev": "hello", "version": 1, "file": cur["file"],
                             "duration": cur["duration"], "position": state["position"],
                             "presets": ["sd480"], "preset": 0, "control_keys": True}
                    if not old or chapters is not None:
                        hello["chapters"] = chapters or []
                    send(hello)
                    if mode == "drop" and not dropped:
                        dropped = True
                        client.close()
                        client = None
                else:
                    data = client.recv(65536)
                    if not data:
                        client.close()
                        client = None
                        continue
                    buf += data
                    while b"\n" in buf:
                        line, buf = buf.split(b"\n", 1)
                        cmd = json.loads(line)
                        if log:
                            with open(log, "a") as f:
                                f.write(json.dumps(cmd) + "\n")
                        reply = _reply(cmd)
                        c = cmd.get("cmd")
                        if c == "seek":
                            if "to" in cmd:
                                state["position"] = float(cmd["to"])
                            else:
                                state["position"] += float(cmd.get("by", 0))
                            state["position"] = max(0.0, min(cur["duration"], state["position"]))
                            if state["position"] < cur["duration"]:
                                state["eof"] = False
                        elif c == "pause":
                            state["paused"] = (not state["paused"]) if "paused" not in cmd else bool(cmd["paused"])
                        elif c == "volume":
                            state["volume"] = max(0.0, min(1.0, float(cmd["level"])))   # the player clamps to 1
                        elif c == "mute":
                            state["muted"] = (not state["muted"]) if "muted" not in cmd else bool(cmd["muted"])
                        elif c == "beam":
                            if not beam_ready():
                                reply = _reply(cmd, False, "no hardware timing")
                            else:
                                state["beam"] = (not state["beam"]) if "on" not in cmd else bool(cmd["on"])
                                gate["reason"] = ""
                        elif c == "audio_offset":
                            if "to" in cmd:
                                state["audio_offset"] = float(cmd["to"])
                            else:
                                state["audio_offset"] += float(cmd.get("by", 0))
                            state["audio_offset"] = max(-10.0, min(10.0, state["audio_offset"]))
                        elif c == "status":
                            pass
                        elif c == "fake_input":
                            # Test hook (not in PROTOCOL.md): forward an input
                            # event as if the user did it in the player window.
                            ev = dict(cmd.get("event") or {})
                            send(reply)
                            send(ev)
                            reply = None
                        elif c == "quit":
                            quit_reason = "quit"
                        elif c == "cursor":
                            state["cursor"] = bool(cmd.get("visible"))
                        elif c == "tune":
                            code = cmd.get("code")
                            if not (cmd.get("action") in ("save", "reset") or (isinstance(code, int) and 1 <= code <= 20)):
                                reply = _reply(cmd, False, "tune code must be 1-20")
                            elif cmd.get("action") == "save":
                                reply = save_tune(cmd)
                                if save_delay > 0:
                                    pending_save.append((time.monotonic() + save_delay, reply))
                                    reply = None
                            elif cmd.get("action") == "reset":
                                tune.update(base_tune)
                                state["tuned"] = False
                            elif code <= 18:
                                i = (code - 1) // 2
                                tune[knobs[i]] = round(tune[knobs[i]] + (steps[i] if code % 2 else -steps[i]), 4)
                                state["tuned"] = tune != base_tune
                        elif c == "fullscreen" and not old:
                            on = (not state["fullscreen"]) if "on" not in cmd else bool(cmd["on"])
                            if not on:
                                state["paused"] = True
                                state["beam"] = False
                            state["fullscreen"] = on
                        elif c in ("load", "sub_track", "audio_track") and old:
                            reply = _reply(cmd, False, "unsupported")
                        elif c in ("sub_track", "audio_track"):
                            extra_status[c] = cmd.get("index")
                        elif c == "look" and not old:
                            lp = cmd.get("path") or ""
                            if os.environ.get("FAKE_LOOK_RESTART"):
                                reply = _reply(cmd, False, "needs restart: " + os.environ["FAKE_LOOK_RESTART"])
                            elif not os.path.isabs(lp) or not os.path.exists(lp):
                                reply = _reply(cmd, False, f"open {lp}: no such file")
                            else:
                                state["look"] = lp
                                tune.update(base_tune)
                                state["tuned"] = False
                                print(f"event=look path={lp!r}", file=sys.stderr, flush=True)
                                if look_drop > 0 and state["beam"]:
                                    state["beam"] = False
                                    gate["not_ready_until"] = time.monotonic() + look_drop
                                    print("event=beam_off reason=requalify", file=sys.stderr, flush=True)
                        elif c == "source" and not old:
                            reply = source_cmd(cmd)
                        elif c == "chapter" and not old:
                            reply = chapter(cmd)
                        elif c == "load":
                            reply = load(cmd)
                        else:
                            reply = _reply(cmd, False, f"unknown cmd {c!r}")
                        if reply is not None:
                            send(reply)
                        status()
            now = time.monotonic()
            if drop_at is not None and now - started >= drop_at:
                drop_at = None
                if state["beam"]:
                    state["beam"] = False
                    gate["reason"] = "missed present burst: beam disabled"
                    print("event=beam_off reason=burst", file=sys.stderr, flush=True)
                    status()
            for item in list(pending_save):
                if now >= item[0]:
                    pending_save.remove(item)
                    send(item[1])
            if not state["paused"] and not state["eof"]:
                state["position"] = min(cur["duration"], state["position"] + (now - last) * speed)
                if state["position"] >= cur["duration"]:
                    state["eof"] = True
                    status()
                    if mode == "eof":
                        quit_reason = "quit"
            last = now
            tick += 0.02
            if tick >= 0.1:
                tick = 0.0
                status()
        send({"ev": "exit", "reason": quit_reason, "error": ""})
    finally:
        if client:
            client.close()
        srv.close()
        try:
            os.unlink(sock_path)
        except OSError:
            pass
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
