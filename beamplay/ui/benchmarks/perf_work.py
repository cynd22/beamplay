"""Offscreen GUI-thread work benchmarks; prints timings, never asserts budgets.

Run this script against two package directories in five interleaved pairs:
  python3 -I benchmarks/perf_work.py --ui-dir /tmp/baseline-ui
  python3 -I benchmarks/perf_work.py
No user database, visible display or real player process is used. The MPRIS
case runs a Qt event loop with a recording transport. The periodic case feeds
status at 10 Hz and includes the application's 250 ms Python signal timer;
it does not create QML surfaces or connect to a player or desktop bus.
"""

import argparse
import json
import os
from pathlib import Path
import sys
import tempfile
import time
from types import SimpleNamespace

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("--ui-dir", type=Path, default=Path(__file__).resolve().parents[1])
parser.add_argument("--case", choices=["add", "history", "status", "periodic", "mpris"], default="add")
args = parser.parse_args()
os.environ["QT_QPA_PLATFORM"] = "offscreen"
sys.path.insert(0, str(args.ui_dir))

from PySide6.QtCore import QCoreApplication
from beamplay_ui.db import Library
from beamplay_ui.extras import Extras
from beamplay_ui.models import PlaylistModel
from beamplay_ui.backend import Backend
from beamplay_ui.browser import db_marks, recent_folders

if args.case in ("status", "periodic"):
    from PySide6.QtGui import QGuiApplication
    app = QGuiApplication([])
else:
    app = QCoreApplication([])


def adding(root, count):
    paths = [str(root / f"episode-{i:04d}.mkv") for i in range(count)]
    for p in paths:
        Path(p).touch()
    db = Library(root / "library.db")
    model = PlaylistModel()
    model.changed.connect(lambda: db.save_playlist(model.paths(), model.current))
    backend = SimpleNamespace(playlist=model, notice=SimpleNamespace(emit=lambda _: None))
    obj = SimpleNamespace(backend=backend, db=db)
    # Works with the baseline's one-at-a-time helper and the batch candidate.
    obj._ensure_row = lambda p, rows=None: (Extras._ensure_row(obj, p) if rows is None
                                          else Extras._ensure_row(obj, p, rows))
    # A populated queue exercises the repeated whole-playlist writes too.
    initial = [str(root / f"existing-{i}.mkv") for i in range(500)]
    model.set_items(initial, 250)
    start = time.perf_counter_ns()
    added = Extras.addPaths(obj, paths)
    elapsed = time.perf_counter_ns() - start
    assert added == paths
    assert model.paths() == initial + paths
    assert model.current == 250
    assert db.playlist() == model.paths() and db.playlist_current() == 250
    assert all(db.file(p) is not None for p in paths)
    db.close()
    return elapsed / 1e6


def history(root, count):
    db = Library(root / "library.db")
    tracks = json.dumps({"audio_tracks": [{"index": i, "lang": "eng", "title": "Commentary"}
                                          for i in range(4)],
                         "subtitle_tracks": [{"index": i, "lang": "eng", "title": "Dialogue"}
                                             for i in range(8)]})
    records = []
    for i in range(count):
        path = root / f"show-{i // 50:04d}" / f"episode-{i % 50:03d}.mkv"
        path.parent.mkdir(exist_ok=True)
        path.touch()
        records.append((str(path), 2400, tracks, 600, i % 100 == 0,
                        1000 + i if i % 20 == 0 else None))
    with db.conn:
        db.conn.executemany("INSERT INTO files(path,duration,tracks,last_position,watched,last_played) "
                            "VALUES (?,?,?,?,?,?)", records)
    folder = str(root / "show-0000")
    browser = SimpleNamespace(model=SimpleNamespace(refresh_marks=lambda: db_marks(db)(folder)))
    browser.set_recent = lambda rows: setattr(browser, "recent", recent_folders(rows))
    obj = SimpleNamespace(db=db, _closed=False, _browser=browser,
                          backend=SimpleNamespace(_card=lambda row: Backend._card(None, row)),
                          continueChanged=SimpleNamespace(emit=lambda: None))
    for name, fn in [("continue", lambda: Extras._rebuild_continue(obj)),
                     ("next", lambda: Extras.nextUnwatched(obj, folder))]:
        fn()  # warm SQLite and filesystem pages
        start = time.perf_counter_ns()
        for _ in range(10):
            result = fn()
        elapsed = (time.perf_counter_ns() - start) / 10 / 1e6
        if name == "continue":
            assert obj._continue and obj._recent and browser.recent
        else:
            assert result and os.path.dirname(result) == folder
        print(json.dumps({"case": f"{name}/{count}", "ms": elapsed}), flush=True)
    db.close()


def status_work(root, periodic=False):
    from beamplay_ui.overlay import OverlayController
    from beamplay_ui.session import PlayerSession
    from beamplay_ui import keymap
    import cProfile
    import statistics
    db = Library(root / "library.db")
    session = PlayerSession("/nonexistent", log_dir=str(root))
    backend = Backend(db, binary="/nonexistent", session_factory=lambda _: session)
    overlay = OverlayController(backend, keymap=keymap.build(), watch_keys=False)
    look = root / "look.toml"
    look.write_text("tube_lines = 480\n")
    session._hello = {"fph": "5/2", "crt_hz": 96, "preset": 0,
                      "presets": ["SD"], "duration": 2400, "file": "/local/clip.mkv"}
    session._connected = True
    message = dict(ev="status", position=0, duration=2400, paused=False, eof=False,
                   volume=1.0, muted=False, beam=True, beam_ready=True, message="",
                   fph="5/2", crt_hz=96, source_rate="24000/1001", decode="software",
                   misses=0, audio_offset=.04, audio_offset_base=0, audio_device="silent",
                   audio_track=0, sub_track=None, preset=0, tuned=False, look=str(look),
                   source={"set": {}}, tune={})
    changes = []
    overlay.changed.connect(lambda: changes.append(1))
    for i in range(20):
        message["position"] = i / 10
        session._apply_status(message)
    changes.clear()
    rows = []
    queries, saves = [], []
    db.conn.set_trace_callback(queries.append)
    session.savePosition.connect(lambda *args: saves.append(args))
    profiler = cProfile.Profile() if os.environ.get("BEAMPLAY_UI_PROFILE") else None
    if profiler:
        profiler.enable()
    cpu = time.process_time_ns()
    def update():
        message["position"] = (len(rows) + 20) / 10
        start = time.perf_counter_ns()
        session._apply_status(message)
        rows.append((time.perf_counter_ns() - start) / 1e3)
    elapsed = time.perf_counter_ns()
    signal_ticks = []
    if periodic:
        from PySide6.QtCore import QEventLoop, QTimer, Qt
        loop = QEventLoop()
        feed = QTimer(interval=100, timerType=Qt.TimerType.PreciseTimer)
        signal_tick = QTimer(interval=250)
        signal_tick.timeout.connect(lambda: signal_ticks.append(1))
        def feed_status():
            update()
            if len(rows) == 100:
                loop.quit()
        feed.timeout.connect(feed_status)
        feed.start()
        signal_tick.start()
        loop.exec()
        feed.stop()
        signal_tick.stop()
    else:
        for _ in range(2000):
            update()
    cpu = time.process_time_ns() - cpu
    elapsed = time.perf_counter_ns() - elapsed
    if profiler:
        profiler.disable()
        profiler.dump_stats(os.environ["BEAMPLAY_UI_PROFILE"])
    assert not changes, "position alone invalidated the overlay"
    assert overlay._get_timing()["lines"] == "480p"
    assert overlay._player_status.sub_track is None
    assert not queries and not saves, "steady status triggered database work"
    rows.sort()
    print(json.dumps({"case": "periodic/10hz" if periodic else "status/2000",
                      "mean_us": statistics.mean(rows),
                      "p50_us": rows[len(rows)//2], "p95_us": rows[int(len(rows)*.95)],
                      "p99_us": rows[int(len(rows)*.99)], "max_us": rows[-1],
                      "cpu_us": cpu / 1e3 / len(rows), "process_cpu_ms": cpu / 1e6,
                      "elapsed_ms": elapsed / 1e6, "status_updates": len(rows),
                      "signal_timer_ticks": len(signal_ticks), "sql_statements": len(queries),
                      "position_saves": len(saves), "overlay_signals": len(changes)}), flush=True)
    db.conn.set_trace_callback(None)
    backend.shutdown()
    db.close()


def mpris_burst():
    """Time a property notification during a 20 Hz control/status burst.

    A recording transport avoids the user's session bus. The real MPRIS
    object, Qt timers, snapshots and notification construction are used.
    """
    from PySide6.QtCore import QObject, QTimer, QEventLoop, Signal, Qt
    from beamplay_ui.dbus_qt import BusConnection
    from beamplay_ui.mpris import Mpris

    class RecordingBus(BusConnection):
        def __init__(self):
            QObject.__init__(self)
            self._closed = False
            self.sent = []
        def register(self, *_): pass
        def request_name(self, *_): return True
        def release_name(self, *_): pass
        def send(self, message):
            self.sent.append((time.perf_counter_ns(), message.body))

    class Adapter(QObject):
        changed = Signal()
        def __init__(self):
            super().__init__()
            self.values = {"status": "Playing", "volume": 1.0, "position": 0}
        def state(self): return dict(self.values)

    bus, adapter = RecordingBus(), Adapter()
    mpris = Mpris(adapter, bus)
    loop = QEventLoop()
    feed = QTimer(interval=50, timerType=Qt.TimerType.PreciseTimer)
    check = QTimer(interval=5)
    timeout = QTimer(singleShot=True, interval=3000)
    count = 0
    def update():
        nonlocal count
        count += 1
        adapter.values.update(volume=.2 + count / 100, position=count / 20)
        adapter.changed.emit()
        if count == 20:
            feed.stop()
    def finished():
        if count == 20 and mpris._last["Volume"] == ("d", .4):
            loop.quit()
    feed.timeout.connect(update)
    check.timeout.connect(finished)
    timeout.timeout.connect(loop.quit)
    start = time.perf_counter_ns()
    update()
    feed.start()
    check.start()
    timeout.start()
    loop.exec()
    feed.stop(); check.stop(); timeout.stop()
    mpris.close()
    assert count == 20 and bus.sent and mpris._last["Volume"] == ("d", .4)
    assert all("Position" not in body[1] for _, body in bus.sent)
    print(json.dumps({"case": "mpris/20hz-control-burst",
                      "first_notification_ms": (bus.sent[0][0] - start) / 1e6,
                      "final_notification_ms": (bus.sent[-1][0] - start) / 1e6,
                      "notifications": len(bus.sent), "updates": count}), flush=True)


with tempfile.TemporaryDirectory(prefix="bp-perf-ui-") as tmp:
    if args.case == "mpris":
        mpris_burst()
        sys.exit(0)
    if args.case in ("status", "periodic"):
        status_work(Path(tmp), periodic=args.case == "periodic")
        sys.exit(0)
    for count in ((1, 100, 500) if args.case == "add" else (1000, 10000)):
        root = Path(tmp) / str(count)
        root.mkdir()
        if args.case == "add":
            print(json.dumps({"case": f"add/{count}", "ms": adding(root, count)}), flush=True)
        else:
            history(root, count)
