"""Clean source-frame PNGs; all probing, decoding and disk I/O run in a worker."""

import ctypes
import ctypes.util
from fractions import Fraction
import json
import math
import os
from pathlib import Path
import shlex
import subprocess
import tempfile
import threading

from PySide6.QtCore import QObject, Signal, Slot


def pictures_dir():
    value = os.environ.get("XDG_PICTURES_DIR", "")
    if not value:
        config = os.environ.get("XDG_CONFIG_HOME", "")
        config = Path(config) if os.path.isabs(config) else Path.home() / ".config"
        try:
            for line in (config / "user-dirs.dirs").read_text().splitlines():
                if line.startswith("XDG_PICTURES_DIR="):
                    words = shlex.split(line.split("=", 1)[1], comments=True)
                    value = words[0] if len(words) == 1 else ""
                    break
        except (OSError, ValueError):
            pass
    value = value.replace("${HOME}", str(Path.home())).replace("$HOME", str(Path.home()))
    return (Path(value) if os.path.isabs(value) else Path.home() / "Pictures") / "beamplay"


def timestamp(position):
    ms = round(position * 1000)
    seconds, ms = divmod(ms, 1000)
    minutes, seconds = divmod(seconds, 60)
    hours, minutes = divmod(minutes, 60)
    return f"{hours:02}-{minutes:02}-{seconds:02}.{ms:03}"


def _run(args):
    result = subprocess.run(args, capture_output=True, text=True, timeout=90)
    if result.returncode:
        raise RuntimeError(result.stderr.strip()[:600] or "ffmpeg failed")
    return result.stdout


def _best_video_stream(path):
    """Use the player's av_find_best_stream policy, including decoder support.

    Only opaque pointers cross this stable C API; no FFmpeg struct layout is
    duplicated here. This extra probe is needed only for multi-video files.
    """
    name = ctypes.util.find_library("avformat")
    if not name:
        raise RuntimeError("Cannot select video stream: libavformat is unavailable")
    lib = ctypes.CDLL(name)
    pointer = ctypes.c_void_p
    lib.avformat_open_input.argtypes = [ctypes.POINTER(pointer), ctypes.c_char_p, pointer, pointer]
    lib.avformat_open_input.restype = ctypes.c_int
    lib.avformat_find_stream_info.restype = ctypes.c_int
    lib.av_find_best_stream.restype = ctypes.c_int
    lib.avformat_find_stream_info.argtypes = [pointer, pointer]
    lib.av_find_best_stream.argtypes = [pointer, ctypes.c_int, ctypes.c_int, ctypes.c_int,
                                       ctypes.POINTER(pointer), ctypes.c_int]
    lib.avformat_close_input.argtypes = [ctypes.POINTER(pointer)]
    lib.avformat_close_input.restype = None
    context, decoder = pointer(), pointer()
    try:
        if lib.avformat_open_input(ctypes.byref(context), os.fsencode(path), None, None) < 0:
            raise RuntimeError("Cannot open video for stream selection")
        if lib.avformat_find_stream_info(context, None) < 0:
            raise RuntimeError("Cannot read video stream information")
        index = lib.av_find_best_stream(context, 0, -1, -1, ctypes.byref(decoder), 0)
        if index < 0:
            raise ValueError("No decodable video stream")
        return index
    finally:
        lib.avformat_close_input(ctypes.byref(context))


# Some FFmpeg 9.1 builds (Debian, openSUSE) return nothing for an interval
# without an end, so give one past any film.
WHOLE_FILE_S = 10_000_000


def _last_frame_time(path, stream, format_info):
    """Find the actual final decoded timestamp; duration is only a seek hint."""
    try:
        duration = float(stream.get("duration") or format_info.get("duration") or 0)
    except (ValueError, TypeError):
        duration = 0
    start = max(0.0, duration - 10) if math.isfinite(duration) else 0.0
    while True:
        info = json.loads(_run([
            "ffprobe", "-v", "error", "-threads", "1", "-select_streams", str(stream["index"]),
            "-read_intervals", f"{start}%+{WHOLE_FILE_S}", "-show_frames",
            "-show_entries", "frame=best_effort_timestamp", "-of", "json", path]))
        ticks = [int(f["best_effort_timestamp"]) for f in info.get("frames", [])
                 if f.get("best_effort_timestamp") not in (None, "N/A")]
        if ticks:
            # Playback subtracts the container's origin, not the stream's start.
            origin = Fraction(format_info.get("start_time") or "0")
            return max(0.0, float(max(ticks) * Fraction(stream["time_base"]) - origin))
        if start == 0:
            raise ValueError("No decodable video frame")
        # A longer audio stream or inaccurate duration may put the hint beyond
        # the final video frame. Read from the beginning in that case.
        start = 0.0


def frame_filter(stream, filters):
    """Honour colour tags; untagged SD uses 601, HD uses 709, as in playback."""
    sd = int(stream.get("height", 0)) <= 576 and int(stream.get("width", 0)) < 1280
    standard = "smpte170m" if sd else "bt709"

    def tag(name, default):
        value = stream.get(name)
        return default if value in (None, "unknown", "unspecified") else value

    transfer = tag("color_transfer", "bt709")
    hdr = transfer in ("smpte2084", "arib-std-b67")
    matrix = tag("color_space", "bt2020nc" if hdr else standard)
    primary_default = matrix if matrix in ("bt709", "smpte170m", "bt470bg") else standard
    primaries = tag("color_primaries", "bt2020" if hdr else primary_default)
    full = tag("color_range", "tv") == "pc"
    if hdr and not {"zscale", "tonemap"} <= filters:
        raise RuntimeError("HDR screenshot needs ffmpeg's zscale and tonemap filters")
    if hdr:
        convert = (f"zscale=matrixin={matrix}:primariesin={primaries}:transferin={transfer}"
                   f":rangein={'full' if full else 'limited'}:transfer=linear:npl=100,"
                   "format=gbrpf32le,zscale=primaries=bt709,tonemap=tonemap=mobius:desat=2,"
                   "zscale=transfer=iec61966-2-1:matrix=gbr:range=full,format=gbrp")
    else:
        convert = (f"colorspace=ispace={matrix}:iprimaries={primaries}:itrc={transfer}"
                   f":irange={'pc' if full else 'tv'}:all=bt709:trc=srgb:format=yuv444p")
    if not hdr and (int(stream["width"]) % 2 or int(stream["height"]) % 2):
        # colorspace requires even sizes even for 4:4:4. Pad just for the
        # conversion, then remove that border before display-aspect scaling.
        # FFmpeg autorotates before this filter, so a quarter turn swaps the
        # dimensions reported by ffprobe (which describe the stored picture).
        width, height = int(stream["width"]), int(stream["height"])
        rotation = next((s["rotation"] for s in stream.get("side_data_list", [])
                         if s.get("side_data_type") == "Display Matrix" and "rotation" in s), 0)
        if abs(float(rotation)) % 180 == 90:
            width, height = height, width
        convert = ("pad=w=ceil(iw/2)*2:h=ceil(ih/2)*2," + convert
                   + f",crop=w={width}:h={height}:x=0:y=0")
    # Keep source height and all its detail; make anamorphic pixels square.
    return (convert + ",scale=w='round(iw*sar)':h=ih:flags=lanczos"
            ":in_color_matrix=bt709:out_range=full,format=rgb24,setsar=1")


def save_frame(path, position, directory=None):
    """Return the saved path. No subtitle filter or player look is applied."""
    if not path:
        raise ValueError("No file playing")
    position = float(position)
    if not math.isfinite(position) or position < 0:
        raise ValueError("Invalid playback position")
    path = str(Path(path).absolute())
    info = json.loads(_run(["ffprobe", "-v", "error", "-select_streams", "v",
                            "-show_streams", "-show_format", "-of", "json", path]))
    streams = info.get("streams") or []
    if not streams:
        raise ValueError("No video stream")
    index = _best_video_stream(path) if len(streams) > 1 else int(streams[0]["index"])
    stream = next(s for s in streams if int(s["index"]) == index)
    last = _last_frame_time(path, stream, info.get("format") or {})
    capture = min(position, last)
    available = _run(["ffmpeg", "-hide_banner", "-filters"])
    filters = {line.split()[1] for line in available.splitlines() if len(line.split()) >= 2}
    vf = frame_filter(stream, filters)
    directory = Path(directory) if directory is not None else pictures_dir()
    directory.mkdir(parents=True, exist_ok=True)
    fd, temp = tempfile.mkstemp(prefix=".frame-", suffix=".png", dir=directory)
    os.close(fd)
    try:
        # The reported clock keeps advancing at EOF. Bound both the early
        # seek and frame selection by the actual last source timestamp.
        early = max(0.0, capture - 10.0)
        if capture == last:
            # Select that real final frame directly; no padding/hold duration.
            choose = f"select=gte(t\\,{max(0.0, capture - early - 1e-6)}),"
        else:
            # Shift the target to zero and round frame times up: the latest
            # frame at/before zero wins; a future frame occupies a later slot.
            choose = (f"settb=AVTB,setpts=PTS-floor({capture - early}/TB),"
                      "fps=1:start_time=0:round=up:eof_action=pass,")
        _run(["ffmpeg", "-hide_banner", "-loglevel", "error", "-nostdin", "-y",
              "-threads", "1", "-ss", str(early), "-i", path,
              "-map", f"0:{index}", "-an", "-sn", "-frames:v", "1", "-vf", choose + vf,
              "-filter_threads", "1", "-c:v", "png", "-threads", "1",
              "-color_primaries", "bt709", "-color_trc", "iec61966-2-1",
              "-colorspace", "rgb", "-color_range", "pc", "-update", "1", temp])
        if not os.path.getsize(temp):
            raise RuntimeError("No frame at this position (end of file?)")
        stem = Path(path).stem
        clock = timestamp(position)
        name_max = os.pathconf(directory, "PC_NAME_MAX")
        # Publish complete files without overwriting another capture.
        n = 1
        while True:
            suffix = f" {clock}" + (f" ({n})" if n > 1 else "") + ".png"
            base = stem
            # Filesystems limit encoded bytes, not characters. Recompute the
            # budget when the duplicate counter grows and keep whole characters.
            if name_max > 0:
                while base and len(os.fsencode(base + suffix)) > name_max:
                    base = base[:-1]
            dest = directory / (base + suffix)
            try:
                os.link(temp, dest)
                return dest
            except FileExistsError:
                n += 1
    finally:
        os.unlink(temp)


class ScreenshotSaver(QObject):
    finished = Signal(str)
    _result = Signal(str)

    def __init__(self, parent=None):
        super().__init__(parent)
        self.busy = False
        self._result.connect(self._complete)

    def save(self, path, position):
        if self.busy:
            self.finished.emit("Screenshot already in progress")
            return
        self.busy = True

        def job():
            try:
                message = "saved " + save_frame(path, position).name
            except Exception as exc:
                message = "Screenshot: " + str(exc)
            self._result.emit(message)

        threading.Thread(target=job, daemon=True, name="screenshot").start()

    @Slot(str)
    def _complete(self, message):
        self.busy = False
        self.finished.emit(message)
