# Install the on-demand console service

The optional service opens a console login and starts the helper on demand.
It works for **Folders** with **Direct display** enabled and for the separate
**Direct playlist** tab. You can also [start the helper by hand](kms.md#starting-the-host-by-hand).
**Read [what installing grants](#what-installing-grants) before installing.**
This includes permission to start a passwordless console login as your account.

The installer supports Linux with systemd 257 or newer (logind must expose
whether the desktop can lock), polkit with the numeric subject UID, and the
Arch family’s local PAM files. PAM is the part of Linux that checks account
restrictions and opens a login. Other PAM layouts, including Debian/Ubuntu
and Fedora defaults, need a distribution-specific stack. Keep the built
executable at its installed path. From the repository root, preview the
actual filenames, console number, account and complete contents first.

```sh
sudo beamplay/scripts/install-console-service.sh --dry-run
sudo beamplay/scripts/install-console-service.sh
```

The installer uses the account that invoked sudo. Packagers can pass
`--user LOGIN`, `--binary /absolute/path/to/beamplay` and `--vt NUMBER`.
It excludes consoles with a login or active getty (login prompt), the
foreground console, automatic and reserved gettys, enabled gettys and other
installed helper consoles. Keep the chosen console dedicated to this service.
Only root or the selected account may own the executable and its path
components. Public write access is refused. Group write is allowed only for
the account’s primary group when it has no other members and the file or
directory has no extended access ACL (a list of extra permissions).

It writes three files. Below, *UID* stands for your numeric user ID.

| File | What it changes |
|---|---|
| `/etc/systemd/system/beamplay-console-UID.service` | Tells the system how to open the chosen console and run the helper as you. It starts on request and has no boot entry. |
| `/etc/pam.d/beamplay-console-UID` | Applies local account checks and requires logind, the system login manager, to register this console login. |
| `/etc/polkit-1/rules.d/49-beamplay-console-UID.rules` | Lets a program that polkit identifies as local and active start this one service as your account without a password. The helper exits by itself when idle. |

The installer reloads systemd before adding the polkit rule. If a write or
reload fails, it tries to remove only the files it added and reload again.
Check any paths it could not remove and follow the removal steps below.
If the cleanup reload failed, retry `sudo systemctl daemon-reload`.
Existing installations keep their permissions.

The installer leaves your groups and login prompts alone. To undo it, close console playback, wait for the helper
to exit, then run the following command from the repository root. It removes
those three generated files and reloads the definitions. Your playlists,
saved positions and logs belong to your user account.

```sh
sudo beamplay/scripts/uninstall-console-service.sh
```

If the account has been deleted, pass `--user UID` to the uninstall script,
using the number in the installed filename. Remove these files before reusing
an account name and number together.

## What installing grants

Any program running as your account that polkit
recognises as local and active can open a login on the chosen console without
your password, including while the screen is locked. Locking the desktop
can leave it active. The rule checks both the login name and its numeric ID.
It grants only the start operation. A remote login to your own account can
still relay a request through your user services while your desktop is logged in.

That console runs with your account’s permissions and has no password prompt
or screen locker of its own. If the installed player is in your writable
checkout, another program running as you can replace it. The lock and sleep
checks are designed to stop the unmodified player. They do not restrain other software
running as you. This grants access to the console as your account. It gives
no privileges beyond that account, and the service prevents its programs
from gaining privileges by executing another program.

**What the unmodified service checks.** The helper asks the system login
manager for the private socket sender’s login. Plasma normally starts desktop
programs under the shared user manager, where they have no login of their
own. In that case both the library relay and the helper check the account’s
designated display login. It must be local, graphical, in front on seat0,
able to lock and currently unlocked. A missing display login or unreadable
lock state stops the handover.

The service watches that login during playback. On lock, logout, sleep or lost
contact with the login manager it attempts to stop the player and bring the
desktop back. The desktop handles unlocking. Playback after wake requires
another press. Closing the library also stops its player. The helper exits
on idle after an abandoned start or the last playback request. Status checks
do not extend its lifetime. The installer grants permission to start
the unit only. The library asks its own player to stop through the sender.

The desktop must report lock events. Lock and the console switch can race.
Linux limits how long the helper may delay sleep for cleanup.
Startup, playback handover and return have worked on one setup. Lock,
suspend, removal and film-length operation still need live verification.
See [recovery](kms.md#if-the-player-hangs) if playback stalls.

If startup fails, the library shows the reason. The system service's log is
available with the following command. The helper also writes
`~/.local/state/beamplay/logs/kms-host.log`.

```sh
journalctl -b -u "beamplay-console-$(id -u).service"
```

**Why it works this way.** [The designs compared beforehand](kms-host-startup-options.md) are
background from November 2026. You do not need them to install or use the service.
