"""Run the actual scripts unprivileged against a temporary filesystem and fake seat."""
import fcntl
import importlib.util
import os
from pathlib import Path
import pwd
import shutil
import subprocess
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch

SCRIPTS = Path(__file__).resolve().parents[1] / "scripts"
SPEC = importlib.util.spec_from_file_location("console_service", Path(__file__).with_name("console_service.py"))
service = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(service)


@unittest.skipIf(os.geteuid() == 0, "installer fixtures run as an ordinary user")
class InstallTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.etc = self.root / "etc"
        for directory in ("etc/pam.d", "etc/systemd/system", "etc/polkit-1/rules.d",
                          "sys/class/tty/tty0", "bin", "dev"):
            (self.root / directory).mkdir(parents=True)
        for name in ("system-login", "system-local-login", "system-auth"):
            (self.etc / "pam.d" / name).touch()
        (self.root / "sys/class/tty/tty0/active").write_text("tty1\n")
        for i in range(1, 16):
            (self.root / f"dev/tty{i}").touch()
        self.binary = self.root / "player" / "beamplay"
        self.binary.parent.mkdir()
        self.binary.touch(mode=0o755)
        self.user = pwd.getpwuid(os.getuid()).pw_name
        self.unit = self.etc / f"systemd/system/beamplay-console-{os.getuid()}.service"
        self.env = dict(os.environ, BEAMPLAY_SERVICE_ROOT=temp.name, SUDO_USER=self.user,
                        PATH=str(self.root / "bin") + ":" + os.environ["PATH"])
        self.command("loginctl", """case "$1" in list-sessions) echo 'c2 ignored columns';; show-session) echo 8;; *) exit 1;; esac""")
        self.command("systemd-analyze", """echo '[Login]'
echo 'NAutoVTs=5'
echo 'ReserveVT=7'""")
        self.command("systemctl", """case "$*" in
 daemon-reload)
    echo reload >> "$BEAMPLAY_SERVICE_ROOT/reloads"
    if [ -n "$FAIL_RELOAD" ]; then
        test -z "$(ls "$BEAMPLAY_SERVICE_ROOT/etc/polkit-1/rules.d")" || echo granted >&2
        echo simulated >&2
        exit 1
    fi;;
 *" --value") echo "${UNIT_STATE:-inactive}";;
 *getty@tty6.service*) echo ActiveState=active; echo UnitFileState=disabled;;
 *autovt@tty9.service*) echo ActiveState=activating; echo UnitFileState=disabled;;
 *tty10.service*) echo ActiveState=inactive; echo UnitFileState=enabled;;
 "show "*) echo ActiveState=inactive; echo UnitFileState=disabled;;
 *) exit 1;;
esac""")

    def command(self, name, body):
        dest = self.root / "bin" / name
        dest.write_text("#!/bin/sh\n" + body + "\n")
        dest.chmod(0o755)

    def files(self):
        return {p.relative_to(self.etc): (p.stat().st_ino, p.read_bytes())
                for p in self.etc.rglob("*") if p.is_file()}

    def script(self, *args, action="install", ok=True):
        cmd = [SCRIPTS / f"{action}-console-service.sh", "--binary", self.binary, *args]
        result = subprocess.run(cmd, capture_output=True, text=True, env=self.env, timeout=5)
        self.assertEqual(result.returncode == 0, ok, result.stdout + result.stderr)
        return result.stdout + result.stderr

    def test_preview_install_repeat_remove(self):
        before = self.files()
        preview = self.script("--dry-run")
        self.assertEqual(before, self.files())
        self.assertIn("Console tty11", preview)
        self.assertEqual(preview, self.script())
        after = self.files()
        self.assertEqual(len(after.keys() - before.keys()), 3)
        self.script()
        self.assertEqual(after, self.files())
        self.assertEqual(self.script("--dry-run", action="uninstall").count("Remove "), 3)
        self.assertEqual(after, self.files())
        self.script(action="uninstall")
        self.assertEqual(before, self.files())
        self.assertIn("Already removed", self.script(action="uninstall"))

    def test_failed_reload_withdraws_only_new_files(self):
        before = self.files()
        reloads = self.root / "reloads"
        self.env["FAIL_RELOAD"] = "1"
        self.script("--dry-run")
        self.assertFalse(reloads.exists())
        failure = self.script(ok=False)
        self.assertIn("simulated", failure)
        self.assertNotIn("granted", failure)
        self.assertIn("sudo systemctl daemon-reload", failure)
        self.assertEqual(reloads.read_text().splitlines(), ["reload", "reload"])
        self.assertEqual(before, self.files())
        del self.env["FAIL_RELOAD"]
        self.script()
        self.unit.unlink()
        next((self.etc / "polkit-1/rules.d").glob("*.rules")).unlink()
        partial = self.files()
        self.env["FAIL_RELOAD"] = "1"
        self.script(ok=False)
        self.assertEqual(partial, self.files())

    def test_contended_directory_lock(self):
        before = self.files()
        directory = os.open(self.unit.parent, os.O_DIRECTORY)
        self.addCleanup(os.close, directory)
        fcntl.flock(directory, fcntl.LOCK_EX)
        self.assertIn("unit directory is busy", self.script(ok=False))
        self.assertEqual(before, self.files())

    def test_untrusted_binary_or_parent(self):
        for component in (self.binary, self.binary.parent):
            with self.subTest(component=component):
                component.chmod(0o757)
                self.assertIn(str(component), self.script(ok=False))
                self.assertFalse(self.unit.exists())
                component.chmod(0o755)

    def test_group_writable_binary_and_parent(self):
        uid = os.getuid()
        gid = self.binary.stat().st_gid
        account = SimpleNamespace(pw_name=self.user, pw_uid=uid, pw_gid=gid)
        for component in (self.binary, self.binary.parent):
            component.chmod(0o775)
            for primary, other_primary, members, allowed in (
                    (gid, gid + 1, [], True),
                    (gid, gid + 1, [self.user], True),
                    (gid, gid, [], False),
                    (gid, gid + 1, ["another-user"], False),
                    (gid + 1, gid + 1, [self.user], False)):
                with self.subTest(component=component, primary=primary, other=other_primary, members=members):
                    account.pw_gid = primary
                    other = SimpleNamespace(pw_uid=uid + 1, pw_gid=other_primary)
                    with (patch.object(service.pwd, "getpwuid", return_value=account),
                          patch.object(service.pwd, "getpwall", return_value=[account, other]),
                          patch.object(service.grp, "getgrgid", return_value=SimpleNamespace(gr_mem=members))):
                        if allowed:
                            self.assertEqual(service.check_binary(self.binary, self.root, uid), self.binary)
                            with patch.object(service.os, "getxattr", return_value=b"extended ACL"):
                                with self.assertRaisesRegex(ValueError, str(component)):
                                    service.check_binary(self.binary, self.root, uid)
                        else:
                            with self.assertRaisesRegex(ValueError, str(component)):
                                service.check_binary(self.binary, self.root, uid)
            component.chmod(0o755)

    def test_binary_symlink_and_foreign_owner(self):
        link = self.root / "link"
        link.symlink_to(self.binary.relative_to(self.root))
        self.assertIn(f"executable {self.binary}", self.script("--dry-run", "--binary", link))
        # A writable directory in the supplied path can replace the symlink.
        other = self.root / "shared"
        other.mkdir()
        other.chmod(0o777)
        (other / "link").symlink_to(link)
        self.assertIn(str(other), self.script("--binary", other / "link", ok=False))
        # Even a private directory must belong to root or the selected user.
        different = next(p.pw_name for p in pwd.getpwall() if p.pw_uid not in (os.getuid(), 0))
        self.assertIn("writable only", self.script("--user", different, ok=False))

    def test_wrappers_ignore_inherited_path(self):
        poison = self.root / "caller-path"
        poison.mkdir()
        self.env["PATH"] = str(poison)
        for name in ("python3", "dirname", "loginctl", "systemctl", "systemd-analyze"):
            fake = poison / name
            fake.write_text("#!/bin/sh\nexit 93\n")
            fake.chmod(0o755)
        self.script()
        self.script(action="uninstall")

    def test_remove_after_account_deletion(self):
        before = self.files()
        self.script()
        # Move the generated files to an unused UID's three known names.
        absent = 4000000000
        with self.assertRaises(KeyError):
            pwd.getpwuid(absent)
        for name in self.files().keys() - before.keys():
            path = self.etc / name
            path.rename(path.with_name(path.name.replace(f"console-{os.getuid()}", f"console-{absent}")))
        self.script("--user", str(absent), action="uninstall")
        self.assertEqual(self.files(), before)

    def test_console_lifecycle_directives(self):
        self.script()
        lines = self.unit.read_text().splitlines()
        for line in ("StandardInput=tty-fail", "TTYReset=yes", "TTYVHangup=yes",
                     "TTYVTDisallocate=yes", "KillMode=mixed", "NoNewPrivileges=yes",
                     "CapabilityBoundingSet=", f"User={os.getuid()}"):
            self.assertIn(line, lines)

    def test_explicit_console(self):
        self.script("--vt", "15")
        self.assertIn("TTYPath=/dev/tty15", self.unit.read_text())
        self.assertIn("tty15", self.script("--dry-run"))

    def test_busy_reserved_sessions_and_gettys(self):
        before = self.files()
        for vt in (1, 5, 6, 7, 8, 9, 10, 64):
            with self.subTest(vt=vt):
                self.assertIn("no free", self.script("--vt", str(vt), ok=False))
        self.assertEqual(before, self.files())

    def test_inventory_failure(self):
        self.command("loginctl", "exit 1")
        self.assertIn("list-sessions", self.script(ok=False))
        self.assertFalse(self.unit.exists())

    def test_unsupported_pam_and_root(self):
        (self.etc / "pam.d/system-local-login").unlink()
        self.assertIn("only been made for Arch Linux", self.script(ok=False))
        self.assertIn("non-root", self.script("--user", "root", ok=False))

    def test_preserve_unrelated_or_edited_files(self):
        self.unit.write_text("existing administrator file\n")
        before = self.files()
        self.assertIn("unrelated", self.script(ok=False))
        self.assertIn("unrelated", self.script(action="uninstall", ok=False))
        self.assertEqual(before, self.files())

    def test_refuse_symlink_or_active_removal(self):
        self.unit.symlink_to(self.root / "missing")
        self.assertIn("symlink", self.script(ok=False))
        self.unit.unlink()
        self.script()
        before = self.files()
        self.env["UNIT_STATE"] = "active"
        self.assertIn("close playback", self.script(action="uninstall", ok=False))
        self.assertEqual(before, self.files())

    def test_filled_unit(self):
        self.script()
        verifier = shutil.which("systemd-analyze")
        if not verifier:
            self.skipTest("systemd-analyze unavailable")
        result = subprocess.run([verifier, "verify", "--man=no", "--generators=no", self.unit],
                                capture_output=True, text=True)
        if result.returncode and result.stderr.splitlines() == [
                "Failed to turn off SO_PASSRIGHTS on user lookup socket, ignoring: Operation not permitted",
                "Failed to enable SO_PASSCRED on handoff timestamp socket: Operation not permitted"]:
            self.skipTest("systemd-analyze cannot create its manager sockets in this sandbox")
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_rule_decisions(self):
        self.script()
        rule, = (self.etc / "polkit-1/rules.d").glob("*.rules")
        node = shutil.which("node")
        if not node:
            self.skipTest("node unavailable for offline rule evaluation")
        harness = """const fs = require("node:fs"), vm = require("node:vm");
const [rule, user, uid, unit] = process.argv.slice(1);
let check;
vm.runInNewContext(fs.readFileSync(rule, "utf8"), {
    polkit: {Result: {YES: true}, addRule: fn => {check = fn;} }
});
for (const id of ["org.freedesktop.systemd1.manage-units", "other"])
for (const who of [user, "unrelated-user"])
for (const number of [Number(uid), Number(uid)+1, undefined])
for (const local of [true, false])
for (const active of [true, false])
for (const name of [unit, "other.service"])
for (const verb of ["start","stop","restart","kill","set-property",undefined]) {
    const result = check({id, lookup: key => ({unit: name, verb})[key]}, {uid: number, user: who, local, active});
    const expected = id.endsWith(".manage-units") && local && active && who === user &&
                     number === Number(uid) && name === unit && verb === "start";
    if ((result === true) !== expected) process.exit(1);
}"""
        subprocess.run([node, "-e", harness, rule, self.user, str(os.getuid()), self.unit.name], check=True)


if __name__ == "__main__":
    unittest.main()
