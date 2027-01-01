# Starting the direct-display host without a boot-time login

Design research from 2026-11-13. It compared four ways to create a text
console login for the direct-display helper. Option B led to the installed
implementation. This page describes the proposals and their assumptions
at the time of the comparison. See the [console service guide](console-service.md)
for current setup, behaviour and limitations.

## Terms and the original workflow

- **PAM** (Pluggable Authentication Modules) is the system’s login setup:
  it checks account rules and opens/closes a login environment. Opening a
  PAM session does not itself mean someone typed a password.
- **logind** is systemd’s service tracking logins, consoles and device access.
- A **seat** is a group of displays and input devices; this machine uses `seat0`.
- A **session** is one registered login environment, such as Plasma or tty3.
  A **session scope** is systemd’s group of processes belonging to that login.
- **polkit** decides whether an ordinary process may request a privileged
  system action, such as starting one fixed system service.

At the time, starting direct mode meant switching to tty3, logging in and running `beamplay/scripts/kms-play.sh FILE`
([direct-mode instructions](kms.md#how-to-run-it)). The integrated handover
added a host waiting on that text console for playback requests. A and B
replace that host login. C changes how the player borrows devices and
needs a session creator. D uses a separate authenticated login.

## Evidence and limits

Labels used below: **Fact** = installed documentation or inspected code;
**Reasoned** = a design consequence of those facts; **Unverified** = needs
a machine experiment. These are confidence labels, not test results.

Sources read locally (no network):

- Handover code at `eb452bb7e6fba78e39d50029e3f171b97f497ccb`:
  `docs/kms.md`, section “From the library”; `beamplay/internal/kmshost/`
  (`console.go`, `host.go`, `runner.go`, `protocol.go`, `send.go`);
  `beamplay/scripts/kms-host.sh`; and the terminal/display acquisition in
  `beamplay/internal/present/native_kms.h`.
- Installed systemd **262.1-1-arch**: `systemd.exec(5)` sections
  “User/Group Identity”, “Standard Input/Output”, “TTYPath”; `pam_systemd(8)`
  description and environment; `org.freedesktop.login1(5)` manager/session
  methods and signals; `org.freedesktop.systemd1(5)` security;
  `logind.conf(5)` (`NAutoVTs`, `ReserveVT`); `sd_session_is_active(3)` and
  `sd_session_get_seat(3)`.
- `agetty(8)` (`--autologin`, `--login-program`, `--login-options`),
  `login(1)` (`-f`, `-s`, `LOGIN_SHELL_FALLBACK`), `systemd-run(1)`;
  `/usr/lib/systemd/system/getty@.service`, `user@.service`,
  `/etc/pam.d/{login,system-local-login,system-login}`,
  `/usr/lib/pam.d/systemd-user`, and the installed systemd1 polkit policy.

The original sandbox denied logind bus introspection. The comparison used
code and installed manuals for seat and controller behaviour.

## Requirements of the host at the time

**Fact (code):** `kmshost.OpenConsole` opens `/dev/tty`, checks `VT_GETSTATE`,
and finds its VT number from a standard descriptor pointing to `/dev/ttyN`.
An environment variable naming VT 3 is insufficient. The host must have a
controlling text terminal and, in practice, stdin attached to that terminal.
It uses `VT_ACTIVATE` on its own terminal, waits up to five seconds for the
switch, then normally waits another 300 ms before starting the player.

The host and player run as the same user as the library. The host's private
socket has mode 0600, and it checks the client's Unix UID. Only arguments
and working directory cross the socket; the player inherits the **host's**
environment. PAM must supply the correct home/runtime environment, including
`XDG_RUNTIME_DIR`, so both ends find the same socket and PipeWire. Do not
import the desktop's `DISPLAY`/`WAYLAND_DISPLAY` into this terminal service;
the launcher rejects those variables.

**Fact (code):** the player opens `/dev/dri/cardN` itself to resolve the
connector (`native_kms.h`: `kms_find_connector`), and the Vulkan driver
also opens its own DRM handles. Neither uses a logind-provided descriptor.
It reads keyboard bytes from the terminal and holds VT switching in
`VT_PROCESS` mode without acknowledging a release request. It has no
logind device pause/resume implementation. Changing startup does not repair
those limitations.

**Fact (code):** losing the sender stops the player (SIGTERM, SIGKILL after
five seconds), and the host attempts to restore the previous VT. A host
death sends SIGTERM to its child through `Pdeathsig`, but does not itself
guarantee a switch back. Terminal restoration has a host backstop. There
are no lock-state or `PrepareForSleep` checks in the inspected host.

## Comparison at a glance

| Choice | One-time installation | Privileged part | Fit for this host |
|---|---|---|---|
| A. Autologin getty, helper instead of shell | Per-VT getty override and restricted login wrapper | Existing getty/login/PAM machinery | Smallest boot-time adaptation; leaves an unauthenticated session available |
| B. On-demand system service as the user | Fixed unit, PAM session stack, narrowly scoped start permission | PID 1 opens the terminal and PAM session | Best next step; keep library changes small |
| C. logind device controller | B's session launcher plus device/lifecycle code | Existing logind opens devices | Better revocation model, larger player change; does not replace B |
| D. Authenticated display-manager session | Session entry and helper wrapper | Existing SDDM/PAM login | Preserves a login boundary, but changes the user's workflow |

No option needs membership in `input`, a setuid player, or an additional
root daemon waiting for media requests. Existing PID 1, logind and the
display manager remain system services. PAM/login may also retain session
housekeeping processes: inspect their UIDs and lifetimes in the experiment,
rather than assuming every supporting process runs as the user.

## A. Autologin on a spare VT, running only the host

**Install once.** An administrator selects a genuinely unused VT, adds a
per-instance getty override, and explicitly enables that instance at boot.
`NAutoVTs` merely starts gettys when unused VTs are visited; it is not a
promise that this host starts at boot. Leave the reserved recovery getty
and the display manager's VT alone (`ReserveVT` defaults to 6).

Use normal `login` with `agetty --autologin LOGIN`, and a login-shell
override (`login -s`) for this VT only: a root-owned wrapper that executes
the host and exits when it ends. Keep PAM session setup. Do not replace
the user's normal shell globally or run the host from an interactive
shell's `.profile`. Check that login shell fallback cannot produce a shell
if the wrapper is absent or broken.

**Privileges and confidence.** **Fact:** autologin passes `-f` to login and
skips password authentication; login supports a shell override. Agetty's
`--login-program` replacement runs as root: pointing it directly at the
player would be wrong, and would bypass normal login/PAM unless replaced
explicitly. **Reasoned:** the normal login path with a helper wrapper gives
the same terminal/session context as the present manual login.
**Unverified:** inactive-VT startup, local PAM behaviour and device access.
Root-owned launch configuration must select the user before executing any
user-writable player binary.

**Physical access and lock.** This deliberately creates a login without a
password, even while Plasma is locked or nobody has logged into Plasma.
With a wrapper that never falls through to a shell, typing at the idle host
does not by itself run commands. Nevertheless, anyone who switches to this
VT can see console contents and operate a running film with the user's
permissions. A wrapper mistake can expose the whole account. Even a correct
wrapper exposes the player/media parsers under that account. **Reasoned:**
Plasma's lock screen does not protect this separate session; this weakens
the machine's locked-state boundary unless the host implements the policy
below. Locking Plasma does not terminate a text login automatically.

**Suspend/resume and failures.** The current host has no sleep handling;
whether playback or display acquisition survives resume is **unverified**.
Getty can restart a failed login/host, potentially causing a restart loop.
Use a restart delay/rate limit, no shell fallback, and preserve an
independent password-protected recovery VT. Host/socket/player failures
otherwise have the existing behaviour described above. A boot-started
session also persists independently of library logout; it needs explicit
lifetime control if that is not intended. If login retains a root session
monitor for the whole boot, that also conflicts with this design's
constraint of no always-running root process; its credentials must be measured.

## B. An on-demand system service, executed as the user

**An ordinary user service is insufficient.** **Fact:** the user manager is
shared across the user's sessions and is outside their session scopes
(`pam_systemd(8)`). Linger keeps that manager alive; it does not give it a
VT. `TTYPath=` only selects a device. `StandardInput=tty` establishes a
controlling terminal if the caller can acquire it; it does not register a
login session or grant the user manager permission to open arbitrary VTs.
Setting `XDG_SESSION_ID` cannot move a process into a session. `PAMName=` is
documented under system-service identity settings; using it in the user's
unprivileged user manager is not the privileged login mechanism needed here.

**Install once.** A root-owned, fixed system unit uses `User=LOGIN`,
`PAMName=beamplay-kms`, `TTYPath=/dev/ttyN`, and
`StandardInput=tty-fail`. A dedicated PAM file provides account/session
checks and includes `pam_systemd`; it must fail startup if session
registration fails. Declare the seat, VT, session type/class explicitly
where needed. Supply an absolute executable and working directory, preserve
stdin as the VT, journal the logs, and restore the terminal on exit.
Coordinate with getty/autovt for this one VT so they cannot race. Avoid
`tty-force`, which can steal another session's terminal.

Do not enable this service at boot. The library starts it, waits for the
existing private socket to answer a ping, then submits its ordinary request.
Stop it when the library/session ends; also stop a failed startup. Choose
explicit stop timeouts and prove that both the host and player terminate:
`PAMName=` may move children into a separate session scope, so the original
service's process-group cleanup alone must not be assumed sufficient.

Grant start/stop permission only for this fixed unit, user and allowed
verbs, through a reviewed polkit rule or a fixed privileged launcher. No
arbitrary transient units, caller-selected `User=`, commands, environment,
VTs or `SetUnitProperties`; no broad `manage-units` grant. The installed
default systemd policy asks for administrator authentication. The exact
polkit action details and the library's caller context need verification;
a user-service caller may not appear as an active desktop-session process.
An unrestricted passwordless `systemd-run`/`systemctl` sudo rule is not an
acceptable substitute.

**Can there be a session without a login?** **Fact:** `PAMName=` opens a PAM
session for a system unit's `User=`, and `pam_systemd` registers sessions.
`StandardInput=tty[-fail]` provides the controlling terminal. **Reasoned:**
PID 1 can therefore create a VT session without running getty or asking for
a password; administrator authorization of the fixed unit is the admission
decision. This does not authenticate the person at the keyboard.
**Unverified:** that this machine registers the desired inactive `seat0`
session, that device permissions then follow activation, and that no PAM
module changes these expectations. The existing login stack makes
`pam_systemd` optional, so checking only “service started” is insufficient.

**Physical access and lock.** No extra session exists before the service
starts or after it stops. No interactive shell is launched. **Reasoned:**
this reduces exposure compared with boot autologin, but while running it
is still a separate, unauthenticated session with the user's permissions.
An active Plasma session can remain active while locked. A polkit
“active user” test alone is therefore insufficient. The private socket
authenticates a UID, not an unlocked session. The host must refuse requests
while the initiating desktop is locked, ended, or cannot be identified, and
end playback on locking. Otherwise physical users can reach an unprotected
player by visiting its VT even though Plasma remains locked.

**Suspend/resume and failures.** Use the shared policy below. For now, the
host has no such policy, so merely installing this unit is not a releasable
lock/suspend solution. A busy VT should fail with `tty-fail`, not hang or
steal it; PAM failure should leave no listening socket. Duplicate hosts,
runtime-directory mismatches, permission failures, or readiness timeouts
must leave the desktop usable and report an actionable library error.
DRM ownership can still fail after a successful session startup. In
particular, socket readiness does not prove the 300 ms handover delay works.

## C. Ask logind for display and input devices

This is a later player change, not a replacement for B’s session launcher.
Instead of opening display and keyboard devices directly, the host asks
logind to lend it access and handles logind taking that access away when
another session becomes active. **Fact (`login1(5)`):** the session’s owner
can request control without root; replacing an existing controller requires
root and must not be used to displace KWin.

**Install once.** Keep B’s session creator and add a persistent D-Bus device
controller. Its core calls are `TakeControl(false)` and `TakeDevice`;
`PauseDevice` and `ResumeDevice` tell it to stop using a device or adopt a
replacement handle. Inactive sessions cannot have their devices resumed.
Creating sessions belongs to PAM, not direct calls to `CreateSession`.
These names are implementation references; they are not commands to run by hand.

**Unverified integration:** the player opens a DRM card for connector lookup,
and the driver opens its own display handles (`beamplay/internal/present/native_kms.h`, `kms_find_connector`). Adding a
logind handle alongside those does not make them revocable. Rendering/input
must use managed handles or deliberately release and recreate ownership;
the current refusal to release the VT must also change. This is substantially
more work than starting the host automatically.

**Physical access, sleep and failures.** Device revocation protects inactive
sessions; it does not lock an active playback session or authenticate its
user. `LockedHint` reports desktop lock state, not a command that revokes
devices. C still needs B’s lock/lifetime policy. Pause rendering/input on
device loss, acknowledge a requested pause, replace handles on resume, and
stop on a lost bus/controller. Do not resume a film automatically after
sleep. Those are documented API requirements plus a **reasoned** policy;
working Vulkan recovery here remains **unverified**.

## D. Let the display manager authenticate a dedicated playback session

**Install once.** Add a display-manager session entry and root-owned wrapper
that starts the host/library workflow after normal SDDM authentication.
Do not enable autologin. The display manager and PAM arrange the VT and
session as they do for an ordinary desktop login. No new root daemon or
device-group membership is needed. **Reasoned:** this reuses an existing
authentication boundary and avoids a passwordless boot session.

**Physical access and lock.** A person must authenticate before entering
the session. However, a host-only session has no lock screen of its own:
switching back to locked Plasma does not lock that host session. It must
end on lock/sleep or provide an authenticated locker. Returning to the
greeter must really end its session, without a shell fallback.

**Suspend/resume and failures.** End playback/session before sleeping and
require login again, rather than promise transparent GPU recovery. Failed
startup should return to the greeter; a crashed player still needs display
and terminal cleanup. **Unverified:** SDDM session-wrapper details and
session cleanup on this installation. This is an architectural alternative,
not a drop-in fix: it does not start direct playback seamlessly from the
already-running Plasma library. It is preferable only if that workflow
change is acceptable.

## Proposed lock and sleep policy

**Recommendation (not existing behaviour):** associate the host with the
specific initiating desktop session, never just “some session of UID
1000”. Reject new playback unless that session is present, unlocked and
eligible to start the handover. Subscribe to lock requests, `LockedHint`
changes and session removal, recheck immediately before activation, and
cancel pending handovers as well as active playback. A lost bus or unknown
lock state means stop/refuse. Do not interpret loss of desktop `Active`
alone as locking: normal playback deliberately makes that session inactive.
All entry points, including the private socket, need this policy.

On a lock request, stop the player, release display/input ownership and
return to the initiating desktop **without unlocking it**. Plasma still
owns authentication. On `PrepareForSleep(true)`, do the same; if orderly
cleanup needs time, hold a bounded logind sleep-delay inhibitor and release
it when cleanup finishes. On wake remain stopped until the user unlocks
and explicitly starts playback. Prove bounded cleanup despite the current
VT hold; subscribing to signals without releasing the driver is inadequate.

**Reasoned limitation:** desktop lock notification and a VT handover are
not an atomic security transaction. These checks need race/failure tests;
they protect against physical access, not already-running malicious code
under the user's UID. Neither UID socket checks nor logind is a security
boundary between programs running as that same user.

## Original recommendation and proposed experiment

Choose **B**, initially retaining terminal keyboard input and the existing
player. Add C later when device revocation/full input support is needed.
Avoid boot autologin as the release default. Keep current manual startup
until the session experiment and lock/sleep work establish the claimed
behaviour. There is no need to change HDR, refresh rate, brightness, or beam
defaults to investigate startup.

The first experiment asks only: **can PID 1 create an inactive VT session
as an ordinary user with a controlling terminal, without a getty login?** It does not
test playback, device acquisition, locking, or resume. Run it
from a desktop terminal. It starts only a fixed diagnostic command and
sleep, with no player, mode setting or VT switch. It should cause no visible
change. These steps were proposed during design. The implementation now has its
own [installer and dry run](console-service.md). Replace `LOGIN` with the
local account name if reproducing the original experiment.

1. Check that VT 8 is unused; if it is occupied, stop and choose another
   unused, non-reserved VT, substituting it consistently below. Do not stop
   an existing session or getty to make this experiment fit.

   ```sh
   loginctl seat-status seat0
   loginctl list-sessions
   systemctl is-active getty@tty8.service autovt@tty8.service
   ```

   Expected: no session assigned to VT 8, both getty names inactive. Inspect
   SDDM's actual allocation rather than assuming the desktop uses VT 1.
   A session or active getty on VT 8 means the console is occupied: stop
   rather than trying to take it over. A failed seat/session query means
   availability has not been established; resolve that before continuing.

2. Create a transient system unit, not a user unit. This uses the installed
   login PAM stack solely for the experiment; production needs the dedicated
   stack described above. No password credential is supplied to the child.

   ```sh
   sudo systemd-run --unit=beamplay-vt-proof --collect --expand-environment=no \
     --property=Type=exec --property=User=LOGIN --property=PAMName=login \
     --property=TTYPath=/dev/tty8 --property=StandardInput=tty-fail \
     --property=StandardOutput=journal --property=StandardError=journal \
     --property=TTYReset=yes --property=Restart=no \
     --setenv=XDG_SEAT=seat0 --setenv=XDG_VTNR=8 \
     --setenv=XDG_SESSION_TYPE=tty --setenv=XDG_SESSION_CLASS=user \
     /usr/bin/sh -c 'id -u; printf "session=%s runtime=%s\n" "$XDG_SESSION_ID" "$XDG_RUNTIME_DIR"; readlink /proc/self/fd/0; exec /usr/bin/sleep 300'
   journalctl -b -u beamplay-vt-proof.service --no-pager
   loginctl list-sessions
   ```

   Expected: non-root owner UID, a new session ID, runtime directory
   `/run/user/$(id -u LOGIN)`, stdin `/dev/tty8`, and no monitor change.
   A “started” unit with an empty session ID is a failed experiment.
   A wrong UID means identity setup failed; wrong runtime/stdin paths mean
   the environment or terminal setup failed. Any monitor change means the
   no-activation assumption failed. Stop the proof and retain its journal.
   Permission/PAM errors mean no usable session has been proved.

3. Copy the new session ID from that journal into `proof_session` below.

   ```sh
   proof_session=REPLACE_WITH_THE_NEW_SESSION_ID
   loginctl show-session "$proof_session" \
     -p Name -p Seat -p VTNr -p Type -p Class -p Active -p State -p Leader
   proof_pid=$(systemctl show beamplay-vt-proof.service -p MainPID --value)
   if [ "${proof_pid:-0}" -gt 0 ] 2>/dev/null; then
     ps -o pid,ppid,uid,euid,tty,comm -p "$proof_pid" --ppid "$proof_pid"
   else
     printf '%s\n' 'Proof has ended; skip PID inspection and check cleanup below.'
   fi
   ```

   Expected: `Name=LOGIN`, `Seat=seat0`, `VTNr=8`, `Type=tty`, `Class=user`,
   `Active=no`, normally `State=online`; leader matches the sleep process,
   and its controlling terminal is `tty8`. Record any `(sd-pam)` process's
   UID and lifetime. If it retains root, do not turn this into a persistent
   boot service under a claim that no extra root process remains running.
   `Active=yes` would mean this session became foreground, contrary to the
   experiment. A wrong name, seat, VT, type, class or terminal means session
   registration/terminal setup failed. A different leader or `State` needs
   explanation from the process tree and journal; it is not proof of the
   required sleep session. `MainPID=0` means the proof has already ended:
   the guard skips process inspection rather than listing children of PID 0.
   If anything differs, collect the journal and resolve that discrepancy
   before adding a host or changing permissions. Never “fix” it with `input`
   membership, `tty-force`, or broader DRM/input ACLs.

4. Clean up before 300 seconds elapse (or let sleep exit, then check):

   ```sh
   sudo systemctl stop beamplay-vt-proof.service
   if [ "${proof_pid:-0}" -gt 0 ] 2>/dev/null; then
     ps -o pid,ppid,uid,euid,tty,comm -p "$proof_pid" --ppid "$proof_pid"
   else
     printf '%s\n' 'Proof has ended; skip PID inspection and check cleanup below.'
   fi
   loginctl list-sessions
   systemctl status beamplay-vt-proof.service --no-pager
   ```

   Expected: diagnostic process and new session disappear; the collected
   transient unit may report “not found”. If a session/child remains,
   record it as a cleanup failure; do not terminate the existing desktop
   session. A unit still running means stop/collection did not complete;
   preserve its journal before considering another run. No files were
   installed and nothing was enabled for next boot.

   VT 8 can remain allocated after cleanup: Ctrl+Alt+F8 may show an empty
   console. There is no need to visit it for this proof. The experiment also
   leaves harmless login records (a lastlog entry for tty8 and “session
   opened/closed” journal lines from the installed PAM stack).

Success establishes only B's session/terminal prerequisite. The next code
change can add the fixed unit and readiness handshake; actual handover and
lock/suspend behaviour still need their own narrowly scoped evidence before
calling automatic startup ready for release.
