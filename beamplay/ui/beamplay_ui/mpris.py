"""MPRIS 2 on the session bus as org.mpris.MediaPlayer2.beamplay.

Root (org.mpris.MediaPlayer2) and Player (org.mpris.MediaPlayer2.Player)
interfaces at /org/mpris/MediaPlayer2, plus Properties (Get/GetAll/Set and
PropertiesChanged) and Introspectable. The name is held only while the app
runs: `Mpris.close()` releases it (and the bus drops it when we exit anyway).

The D-Bus side talks to an adapter (extras.PlayerAdapter in the app, a fake in
tests) with:
  state() -> {"status": "Playing"|"Paused"|"Stopped", "title", "url",
              "length": s, "position": s, "volume", "track": int (stable media id),
              "can_next", "can_prev", "can_play", "can_seek"}
  play() pause() play_pause() stop() next() previous() seek_by(s) seek_to(s)
  set_volume(v) raise_() quit() open_uri(uri)
  changed (Qt signal), seeked(float) (Qt signal, position after a jump)

Wire: see dbus_qt.py for why this isn't QtDBus.
"""

from jeepney import HeaderFields, new_method_return, new_signal

from PySide6.QtCore import QObject, QTimer

from .dbus_qt import BusConnection, DBusError, address, header
from .session import MAX_VOLUME

BUS_NAME = "org.mpris.MediaPlayer2.beamplay"
PATH = "/org/mpris/MediaPlayer2"
ROOT = "org.mpris.MediaPlayer2"
PLAYER = "org.mpris.MediaPlayer2.Player"
PROPS = "org.freedesktop.DBus.Properties"
INTROSPECTABLE = "org.freedesktop.DBus.Introspectable"
PEER = "org.freedesktop.DBus.Peer"
NO_TRACK = "/org/mpris/MediaPlayer2/TrackList/NoTrack"

MIME_TYPES = ["video/x-matroska", "video/mp4", "video/webm", "video/x-msvideo",
              "video/quicktime", "video/mp2t", "video/mpeg", "video/ogg", "video/x-m4v"]

INTROSPECT_XML = f"""<!DOCTYPE node PUBLIC "-//freedesktop//DTD D-BUS Object Introspection 1.0//EN"
 "http://www.freedesktop.org/standards/dbus/1.0/introspect.dtd">
<node>
  <interface name="{INTROSPECTABLE}">
    <method name="Introspect"><arg name="xml" type="s" direction="out"/></method>
  </interface>
  <interface name="{PEER}">
    <method name="Ping"/>
    <method name="GetMachineId"><arg name="id" type="s" direction="out"/></method>
  </interface>
  <interface name="{PROPS}">
    <method name="Get"><arg name="interface" type="s" direction="in"/><arg name="name" type="s" direction="in"/><arg name="value" type="v" direction="out"/></method>
    <method name="GetAll"><arg name="interface" type="s" direction="in"/><arg name="props" type="a{{sv}}" direction="out"/></method>
    <method name="Set"><arg name="interface" type="s" direction="in"/><arg name="name" type="s" direction="in"/><arg name="value" type="v" direction="in"/></method>
    <signal name="PropertiesChanged"><arg name="interface" type="s"/><arg name="changed" type="a{{sv}}"/><arg name="invalidated" type="as"/></signal>
  </interface>
  <interface name="{ROOT}">
    <method name="Raise"/>
    <method name="Quit"/>
    <property name="CanQuit" type="b" access="read"/>
    <property name="CanRaise" type="b" access="read"/>
    <property name="Fullscreen" type="b" access="read"/>
    <property name="CanSetFullscreen" type="b" access="read"/>
    <property name="HasTrackList" type="b" access="read"/>
    <property name="Identity" type="s" access="read"/>
    <property name="DesktopEntry" type="s" access="read"/>
    <property name="SupportedUriSchemes" type="as" access="read"/>
    <property name="SupportedMimeTypes" type="as" access="read"/>
  </interface>
  <interface name="{PLAYER}">
    <method name="Next"/>
    <method name="Previous"/>
    <method name="Pause"/>
    <method name="PlayPause"/>
    <method name="Stop"/>
    <method name="Play"/>
    <method name="Seek"><arg name="Offset" type="x" direction="in"/></method>
    <method name="SetPosition"><arg name="TrackId" type="o" direction="in"/><arg name="Position" type="x" direction="in"/></method>
    <method name="OpenUri"><arg name="Uri" type="s" direction="in"/></method>
    <signal name="Seeked"><arg name="Position" type="x"/></signal>
    <property name="PlaybackStatus" type="s" access="read"/>
    <property name="Rate" type="d" access="readwrite"/>
    <property name="MinimumRate" type="d" access="read"/>
    <property name="MaximumRate" type="d" access="read"/>
    <property name="Metadata" type="a{{sv}}" access="read"/>
    <property name="Volume" type="d" access="readwrite"/>
    <property name="Position" type="x" access="read"/>
    <property name="CanGoNext" type="b" access="read"/>
    <property name="CanGoPrevious" type="b" access="read"/>
    <property name="CanPlay" type="b" access="read"/>
    <property name="CanPause" type="b" access="read"/>
    <property name="CanSeek" type="b" access="read"/>
    <property name="CanControl" type="b" access="read"/>
  </interface>
</node>
"""


def us(seconds):
    return int(round(float(seconds or 0.0) * 1_000_000))


def track_path(n):
    return f"/org/beamplay/track/{int(n)}" if n is not None and n >= 0 else NO_TRACK


def metadata(st):
    md = {"mpris:trackid": ("o", track_path(st.get("track")))}
    if st.get("title"):
        md["xesam:title"] = ("s", st["title"])
    if st.get("url"):
        md["xesam:url"] = ("s", st["url"])
    if (st.get("length") or 0) > 0:
        md["mpris:length"] = ("x", us(st["length"]))
    return md


def root_props():
    return {
        "CanQuit": ("b", True), "CanRaise": ("b", True), "Fullscreen": ("b", False),
        "CanSetFullscreen": ("b", False), "HasTrackList": ("b", False),
        "Identity": ("s", "beamplay"), "DesktopEntry": ("s", "beamplay-ui"),
        "SupportedUriSchemes": ("as", ["file"]), "SupportedMimeTypes": ("as", list(MIME_TYPES)),
    }


def player_props(st):
    status = st.get("status") or "Stopped"
    return {
        "PlaybackStatus": ("s", status),
        "Rate": ("d", 1.0), "MinimumRate": ("d", 1.0), "MaximumRate": ("d", 1.0),
        "Metadata": ("a{sv}", metadata(st)),
        "Volume": ("d", min(MAX_VOLUME, float(st.get("volume", 1.0) or 0.0))),
        "Position": ("x", us(st.get("position"))),
        "CanGoNext": ("b", bool(st.get("can_next"))),
        "CanGoPrevious": ("b", bool(st.get("can_prev"))),
        "CanPlay": ("b", bool(st.get("can_play", True))),
        "CanPause": ("b", status != "Stopped"),
        "CanSeek": ("b", bool(st.get("can_seek", status != "Stopped"))),
        "CanControl": ("b", True),
    }


class Mpris(QObject):
    """Owns the bus name while alive. `bus` is a BusConnection (or an address)."""

    def __init__(self, adapter, bus="SESSION", parent=None, name=BUS_NAME):
        super().__init__(parent)
        self.adapter = adapter
        self._own_bus = not isinstance(bus, BusConnection)
        self.bus = bus if not self._own_bus else BusConnection(bus, self)
        self.name = name
        self._last = None
        self.bus.register(PATH, self._handle)
        if not self.bus.request_name(name):
            raise DBusError("org.beamplay.Error.NameTaken", f"{name} is owned by someone else")
        self._owned = True
        # Coalesce the 10 Hz status into at most one PropertiesChanged per 100 ms.
        self._pending = QTimer(self, singleShot=True, interval=100)
        self._pending.timeout.connect(self._emit_changes)
        adapter.changed.connect(self._schedule_changes)
        if hasattr(adapter, "seeked"):
            adapter.seeked.connect(self._on_seeked)
        self._last = self._snapshot()

    def close(self):
        if getattr(self, "_owned", False):
            self._owned = False
            self._pending.stop()
            self.bus.release_name(self.name)
            if self._own_bus:
                self.bus.close()

    # ---- outgoing ----
    def _schedule_changes(self):
        # Keep the first change's deadline: a burst of status/control edges
        # must not postpone its notification until the burst stops.
        if self._owned and not self._pending.isActive():
            self._pending.start()

    def _snapshot(self):
        props = player_props(self.adapter.state())
        props.pop("Position")        # never signalled (MPRIS spec); clients poll it
        return props

    def _emit_changes(self):
        if self.bus.closed or not self._owned:
            return
        now = self._snapshot()
        diff = {k: v for k, v in now.items() if self._last is None or self._last.get(k) != v}
        self._last = now
        if diff:
            self.bus.send(new_signal(address(PATH, None, PROPS), "PropertiesChanged", "sa{sv}as",
                                     (PLAYER, diff, [])))

    def _on_seeked(self, position):
        if not self.bus.closed and self._owned:
            self.bus.send(new_signal(address(PATH, None, PLAYER), "Seeked", "x", (us(position),)))

    # ---- incoming ----
    def _props_for(self, iface):
        if iface == ROOT:
            return root_props()
        if iface == PLAYER:
            return player_props(self.adapter.state())
        raise DBusError("org.freedesktop.DBus.Error.UnknownInterface", f"no interface {iface}")

    def _handle(self, msg):
        iface = header(msg, HeaderFields.interface) or ""
        member = header(msg, HeaderFields.member) or ""
        body = msg.body
        a = self.adapter
        if iface == PROPS:
            if member == "Get":
                props = self._props_for(body[0])
                if body[1] not in props:
                    raise DBusError("org.freedesktop.DBus.Error.UnknownProperty", body[1])
                return new_method_return(msg, "v", (props[body[1]],))
            if member == "GetAll":
                return new_method_return(msg, "a{sv}", (self._props_for(body[0]),))
            if member == "Set":
                iface_, name, (sig, value) = body
                if iface_ == PLAYER and name == "Volume" and sig == "d":
                    a.set_volume(max(0.0, min(MAX_VOLUME, float(value))))
                    return new_method_return(msg)
                if iface_ == PLAYER and name == "Rate":
                    return new_method_return(msg)        # fixed at 1.0
                raise DBusError("org.freedesktop.DBus.Error.PropertyReadOnly", name)
        elif iface == INTROSPECTABLE and member == "Introspect":
            return new_method_return(msg, "s", (INTROSPECT_XML,))
        elif iface == PEER:
            if member == "Ping":
                return new_method_return(msg)
            if member == "GetMachineId":
                try:
                    mid = open("/etc/machine-id").read().strip()
                except OSError:
                    mid = ""
                return new_method_return(msg, "s", (mid,))
        elif iface in (ROOT, ""):
            if member == "Raise":
                a.raise_()
                return new_method_return(msg)
            if member == "Quit":
                QTimer.singleShot(0, a.quit)
                return new_method_return(msg)
        if iface in (PLAYER, ""):
            simple = {"Next": a.next, "Previous": a.previous, "Pause": a.pause,
                      "PlayPause": a.play_pause, "Stop": a.stop, "Play": a.play}
            if member in simple:
                simple[member]()
                return new_method_return(msg)
            if member == "Seek":
                a.seek_by(body[0] / 1_000_000)
                return new_method_return(msg)
            if member == "SetPosition":
                track, pos = body
                st = a.state()
                # Spec: ignore if the track id isn't current or the position is out of range.
                length = us(st.get("length"))
                if track == track_path(st.get("track")) and pos >= 0 and (length <= 0 or pos <= length):
                    a.seek_to(pos / 1_000_000)
                return new_method_return(msg)
            if member == "OpenUri":
                a.open_uri(body[0])
                return new_method_return(msg)
        raise DBusError("org.freedesktop.DBus.Error.UnknownMethod", f"{iface}.{member}")
