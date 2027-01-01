"""Stand-in for `beamplay config get/set` and `beamplay inspect --json`.

config: the "file" at --config PATH (default $FAKE_CONFIG) is JSON
{key: spelled}, or TOML when it isn't JSON (a .toml path is also written as
TOML: `key = spelled`). Values are spelled like the real binary (strings
quoted). `set` validates a few keys like the Go parser and writes nothing on
error; `unset` drops keys. A .toml file keeps its comments. `get` reports `user_keys` (PROTOCOL.md section 4) unless
FAKE_NO_USER_KEYS=1 (an older player).
`unset KEY...` removes keys (a per-device offset entirely).
inspect: prints $FAKE_INSPECT_DIR/<basename>.json if present, else a default.
probe --json: prints {"outputs": $FAKE_OUTPUTS (JSON list; default DP-1 with HDR
on and HDMI-A-1 without), "errors": []}; FAKE_PROBE_FAIL=text fails with it.
"""

import json
import os
import sys
import tomllib

DEFAULTS = {
    "pacing": '"off"', "gpu_priority": '"default"',
    "subtitle_style": '"file"', "subtitle_font": '"Cantarell,DejaVu Sans,sans-serif"',
    "audio_lang": '"jpn,ja"', "audio_drift_correction": "true", "audio_offset_seconds": "0", "beam": "false", "crt_hz": "0",
    "pulldown": "false", "present_queue": "3", "white_nits": "120", "scanline_fit": '"integer"',
    "tube_lines": "0", "color_profile": '"auto"', "output": '""', "fullscreen": "false",
    "reference_nits": "0", "peak_nits": "0", "nominal_hz": "0", "volume": "1",
    "mask_type": '"mg"', "halation": "0", "gamut": '"accurate"',
    "width": "3840", "height": "2160", "mask_size": "2", "beam_sigma": "0.3",
    "gain": "1", "mask_strength": "0.7", "halation_kernel": '"gauss"', "halation_strobe": "true",
    "damper_wires": "0", "video_link": '"rgb"', "pq_mapping": '"absolute"', "phosphor_decay": "0",
    "deband": "false", "deflicker": "0",
}
USER_KEYS = ["pacing", "gpu_priority", "output", "audio_offset_seconds", "audio_device_offset.*", "audio_lang", "audio_drift_correction", "subtitle_style", "subtitle_font", "volume",
             "width", "height", "fullscreen", "reference_nits", "peak_nits", "nominal_hz",
             "present_queue"]
LIVE = ["white_nits", "crt_hz", "pulldown", "mask_type", "halation", "tube_lines", "scanline_fit",
        "gain", "mask_strength", "halation_kernel", "halation_strobe", "damper_wires", "video_link",
        "phosphor_decay", "mask_size", "beam_sigma", "deband", "deflicker"]
STRINGS = {k for k, v in DEFAULTS.items() if v.startswith('"')}


def _spell(v):
    if isinstance(v, bool):
        return "true" if v else "false"
    if isinstance(v, str):
        return json.dumps(v)
    return str(v)


def read_file(path):
    with open(path, "rb") as f:
        data = f.read()
    try:
        return json.loads(data)
    except (json.JSONDecodeError, UnicodeDecodeError):
        pass
    t = tomllib.loads(data.decode())
    out = {}
    for k, v in t.items():
        if isinstance(v, dict):
            for k2, v2 in v.items():
                out[f'{k}."{k2}"'] = _spell(v2)
        else:
            out[k] = _spell(v)
    return out


def _line_key(line):
    code = line.split("#", 1)[0] if '"' not in line else line
    k, eq, _ = code.partition("=")
    return k.strip() if eq and not line.lstrip().startswith("#") else ""


def write_file(path, stored):
    """JSON, or TOML edited in place like the real `config set`/`unset`:
    comments (a `# name:` line) and order stay, a changed key's line is
    rewritten, a new one appended, a removed one dropped."""
    os.makedirs(os.path.dirname(os.path.abspath(path)), exist_ok=True)
    if not path.endswith(".toml"):
        with open(path, "w") as f:
            json.dump(stored, f)
        return
    lines = []
    if os.path.exists(path):
        with open(path) as f:
            lines = f.read().splitlines()
    out, done = [], set()
    for line in lines:
        k = _line_key(line)
        if not k:
            out.append(line)
        elif k in stored and k not in done:
            out.append(f"{k} = {stored[k]}")
            done.add(k)
    out += [f"{k} = {v}" for k, v in stored.items() if k not in done]
    with open(path, "w") as f:
        f.write("".join(l + "\n" for l in out))


def load(path):
    vals = dict(DEFAULTS)
    exists = os.path.exists(path)
    if exists:
        vals.update(read_file(path))
    return vals, exists


def get_obj(path):
    vals, exists = load(path)
    obj = {"path": os.path.abspath(path), "exists": exists, "values": vals,
           "defaults": DEFAULTS, "live_keys": LIVE}
    if os.environ.get("FAKE_NO_USER_KEYS") != "1":
        obj["user_keys"] = USER_KEYS
    return obj


def validate(k, v):
    if k.startswith("audio_device_offset."):
        try:
            float(v)
            return v, None
        except ValueError:
            return None, "audio_device_offset: not a number"
    if k not in DEFAULTS:
        return f'unknown key "{k}"'
    if k in STRINGS:
        if not (v.startswith('"') and v.endswith('"')):
            v = json.dumps(v)
        s = json.loads(v)
        if k == "scanline_fit" and s not in ("integer", "fill", "overscan"):
            return None, "scanline_fit must be integer, fill or overscan"
        return v, None
    if v in ("true", "false") and DEFAULTS[k] in ("true", "false"):
        return v, None
    try:
        x = float(v)
    except ValueError:
        return None, f'strconv.ParseFloat: parsing "{v}": invalid syntax'
    if k == "gain" and x > 1:
        return None, "gain must be <=1"
    if k == "white_nits" and x <= 0:
        return None, "invalid brightness parameter"
    if k == "crt_hz" and x < 0:
        return None, "crt_hz must be 0 (auto) or a positive rate"
    if k == "present_queue" and not 1 <= x <= 6:
        return None, "present_queue must be 1-6"
    return v, None


def main(argv):
    if argv[:1] == ["inspect"]:
        path = argv[-1]
        d = os.environ.get("FAKE_INSPECT_DIR", "")
        j = os.path.join(d, os.path.basename(path) + ".json")
        if d and os.path.exists(j):
            with open(j) as f:
                obj = json.load(f)
        else:
            obj = {"duration": 100.0, "audio_tracks": [], "subtitle_tracks": []}
        obj["path"] = path
        print(json.dumps(obj))
        return 0
    if argv[:2] == ["probe", "--json"]:
        if os.environ.get("FAKE_PROBE_FAIL"):
            print(os.environ["FAKE_PROBE_FAIL"], file=sys.stderr)
            return 1
        outs = json.loads(os.environ.get("FAKE_OUTPUTS") or "null")
        if outs is None:
            outs = [{"name": "HDMI-A-1", "width": 2560, "height": 1440, "nominal_hz": 59.95, "scale": 1.25,
                     "hdr": "incapable", "reference_nits": 0, "peak_nits": 0, "vrr": "incapable"},
                    {"name": "DP-1", "width": 3840, "height": 2160, "nominal_hz": 240, "scale": 1.45,
                     "hdr": "enabled", "reference_nits": 270, "peak_nits": 400, "vrr": "incapable"}]
        print(json.dumps({"outputs": outs, "errors": []}))
        return 0
    if argv[:1] != ["config"]:
        print("fake_cli: config/inspect only", file=sys.stderr)
        return 2
    sub, rest = argv[1], argv[2:]
    path = os.environ.get("FAKE_CONFIG", "config.json")
    if "--config" in rest:
        i = rest.index("--config")
        path = rest[i + 1]
        rest = rest[:i] + rest[i + 2:]
    log = os.environ.get("FAKE_CLI_LOG")
    if log:
        with open(log, "a") as f:
            f.write(json.dumps([sub, path] + rest) + "\n")
    if sub == "get":
        print(json.dumps(get_obj(path)))
        return 0
    if sub == "set":
        vals, _ = load(path)
        errs, new = [], {}
        for pair in rest:
            k, _, v = pair.partition("=")
            res = validate(k, v)
            if isinstance(res, str):
                errs.append(f"{k}: {res}")
                continue
            val, err = res
            if err:
                errs.append(f"{k}: {err}")
            else:
                new[k] = val
        if errs:
            print("\n".join(errs), file=sys.stderr)
            print(f"beamplay: config set: nothing written to {path}", file=sys.stderr)
            return 1
        stored = {}
        if os.path.exists(path):
            stored = read_file(path)
        stored.update(new)
        write_file(path, stored)
        print(json.dumps(get_obj(path)))
        return 0
    if sub == "unset":
        bad = [k for k in rest if k not in DEFAULTS and not k.startswith("audio_device_offset.")]
        if bad:
            print("\n".join(f"{k}: unknown key" for k in bad), file=sys.stderr)
            print(f"beamplay: config unset: nothing written to {path}", file=sys.stderr)
            return 1
        if os.path.exists(path):
            stored = read_file(path)
            for k in rest:
                stored.pop(k, None)
            write_file(path, stored)
        print(json.dumps(get_obj(path)))
        return 0
    return 2


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
