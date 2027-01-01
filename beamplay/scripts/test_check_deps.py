"""Small preflight tests with a private PATH; no builds, GPU or display."""
import os
from pathlib import Path
import subprocess
import tempfile
import unittest


SCRIPT = Path(__file__).with_name("check-deps.sh")


class Dependencies(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.bin = self.root / "bin"
        self.bin.mkdir()
        self.env = dict(os.environ, PATH=str(self.bin), CC="cc",
                        FAKE_QML=str(self.root / "qml"))
        for name in ("ffprobe", "clang-format", "kscreen-doctor",
                     "wayland-info", "busctl", "xdg-open", "ionice", "objdump"):
            self.tool(name, "exit 0")
        self.tool("go", 'echo "${FAKE_GO-go1.27.5-X:nodwarf5}"; echo "${FAKE_CGO-1}"')
        self.tool("ffmpeg", """case "$2" in
 -decoders) echo " V....D h264  H.264"; [ -n "${NO_HEVC-}" ] || echo " V....D hevc  HEVC";;
 -filters) if [ -z "${NO_FIXTURES-}" ]; then echo " .S. zscale V->V"; fi;;
 -encoders) if [ -z "${NO_FIXTURES-}" ]; then echo " V....D libx264 H.264"; fi;;
esac""")
        self.os_release = self.root / "os-release"
        self.os_release.write_text("NAME=Test\nID=arch\n")
        self.env["BEAMPLAY_OS_RELEASE"] = str(self.os_release)
        self.tool("cc", '''input=$(/bin/cat)
case "$input" in *"<${HIDE_HEADER:-never}>"*) exit 1;; esac
exit 0''')
        self.tool("pkg-config", '''if [ "$1" = --exists ] && [ "$2" = "${HIDE_PC:-never}" ]; then exit 1; fi
if [ "$1" = --modversion ]; then echo "${FAKE_PLACEBO:-7.360.1}"; fi
exit 0''')
        self.tool("python3", '''case "$*" in
 *"import ${HIDE_PYTHON:-never}"*) exit 1;;
 *"print(QLibraryInfo.path"*) printf '%s\\n' "$FAKE_QML";;
esac
exit 0''')
        for module in ("QtQuick", "QtQuick/Controls", "QtQuick/Layouts",
                       "QtQuick/Dialogs", "QtQuick/Shapes", "QtQuick/Templates",
                       "QtQuick/Window", "org/kde/kirigami", "org/kde/desktop",
                       "org/kde/layershell"):
            directory = self.root / "qml" / module
            directory.mkdir(parents=True, exist_ok=True)
            (directory / "qmldir").touch()

    def tool(self, name, body):
        path = self.bin / name
        path.write_text("#!/bin/sh\n" + body + "\n")
        path.chmod(0o755)

    def run_check(self, **env):
        return subprocess.run(["/bin/sh", str(SCRIPT)],
                              env=dict(self.env, **env), text=True,
                              capture_output=True, timeout=10)

    def test_complete_installation(self):
        result = self.run_check()
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertNotIn("Warning:", result.stdout)

    def test_unplayed_libplacebo_warns_but_builds(self):
        result = self.run_check(FAKE_PLACEBO="9.999.0")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("no film has been played on libplacebo 9.999.0", result.stdout)

    def test_go_version_and_cgo(self):
        for version in ("go1.24.0", "go1.26.9", "unknown"):
            with self.subTest(version=version):
                result = self.run_check(FAKE_GO=version)
                self.assertEqual(result.returncode, 1)
                self.assertIn("Go 1.27", result.stdout)
        for version in ("go1.27rc1", "go1.28.0", "devel go1.28-abcdef"):
            self.assertEqual(self.run_check(FAKE_GO=version).returncode, 0)
        result = self.run_check(FAKE_CGO="0")
        self.assertEqual(result.returncode, 1)
        self.assertIn("CGO_ENABLED=1", result.stdout)

    def test_missing_fixture_tools_warns(self):
        result = self.run_check(NO_FIXTURES="1")
        self.assertEqual(result.returncode, 0)
        self.assertIn("zscale", result.stdout)
        self.assertIn("libx264", result.stdout)

    def test_missing_go_stops_check_before_build(self):
        (self.bin / "go").unlink()
        for name in ("sh", "dirname", "date"):
            (self.bin / name).symlink_to("/usr/bin/" + name)
        result = subprocess.run(["/bin/sh", str(SCRIPT.with_name("check.sh")), "--cpu-only"],
                                env=self.env, text=True, capture_output=True, timeout=10)
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
        self.assertIn("Missing build dependency: go. Package: go.", result.stdout)
        self.assertNotIn("not found", result.stderr)

    def test_names_follow_the_distribution_family(self):
        for ids, package, command in (
                ("ID=ubuntu\nID_LIKE=debian", "libsdl3-dev", "sudo apt install"),
                ('ID=nobara\nID_LIKE="rhel centos fedora"', "SDL3-devel", "sudo dnf install"),
                ('ID="opensuse-tumbleweed"\nID_LIKE="opensuse suse"', "SDL3-devel", "sudo zypper install"),
                ("ID=cachyos\nID_LIKE=arch", "sdl3", "sudo pacman -S --needed")):
            with self.subTest(ids=ids):
                self.os_release.write_text(ids + "\n")
                result = self.run_check(HIDE_PC="sdl3")
                self.assertEqual(result.returncode, 1)
                self.assertIn("module sdl3. Package: " + package + ".", result.stdout)
                self.assertIn("  " + command + " " + package + "\n", result.stdout)

    def test_install_page_lists_the_same_packages(self):
        page = SCRIPT.parents[2].joinpath("docs", "install.md").read_text()
        page = " ".join(page.replace("\\\n", " ").split())
        empty = self.root / "empty"
        empty.mkdir()
        for family in ("arch", "fedora", "debian", "suse"):
            with self.subTest(family=family):
                self.os_release.write_text("ID=" + family + "\n")
                result = self.run_check(PATH=str(empty))
                command = result.stdout.split("library need:\n")[1].splitlines()[0].strip()
                self.assertIn("```sh " + command + " ```", page)

    def test_unknown_distribution_still_checks(self):
        self.os_release.write_text("ID=nixos\n")
        result = self.run_check(HIDE_PC="sdl3")
        self.assertEqual(result.returncode, 1)
        self.assertIn("Missing build dependency: pkg-config module sdl3.\n", result.stdout)
        self.assertIn("not known for this distribution", result.stdout)
        self.assertNotIn("sudo", result.stdout)

    def test_developer_tools_are_listed_apart(self):
        (self.bin / "clang-format").unlink()
        result = self.run_check()
        self.assertNotIn("library need", result.stdout)
        self.assertIn("Only for working on beamplay itself:\n  sudo pacman -S --needed clang\n", result.stdout)

    def test_ffmpeg_without_common_decoders_warns(self):
        self.os_release.write_text("ID=fedora\n")
        result = self.run_check(NO_HEVC="1")
        self.assertEqual(result.returncode, 0)
        self.assertIn("no hevc decoder", result.stdout)
        self.assertNotIn("no h264 decoder", result.stdout)
        self.assertIn("rpmfusion.org", result.stdout)

    def test_every_dependency_has_a_name_for_every_family(self):
        script, table = SCRIPT.read_text(), SCRIPT.with_name("packages").read_text()
        rows = [line.split() for line in table.splitlines() if line and not line.startswith("#")]
        self.assertTrue(all(len(row) == 5 for row in rows), [r for r in rows if len(r) != 5])
        keys = {row[0] for row in rows}
        self.assertEqual(len(keys), len(rows), "each dependency once")
        used = set()
        for name in ("MODULES", "HEADERS", "QML"):
            body = script.split("<<'" + name + "'\n")[1].split("\n" + name + "\n")[0]
            used |= {line.split()[0] for line in body.splitlines()}
        python = script.split("<<'PYTHON'\n")[1].split("\nPYTHON\n")[0]
        used |= {line.split()[1] for line in python.splitlines()} - {"tomllib", "sqlite3"}
        self.assertEqual(used - keys, set())

    def test_missing_pkg_config_module(self):
        result = self.run_check(HIDE_PC="libavfilter")
        self.assertEqual(result.returncode, 1)
        self.assertIn("pkg-config module libavfilter. Package: ffmpeg.", result.stdout)

    def test_missing_compiler_or_pkg_config(self):
        for binary, package in (("cc", "gcc"), ("pkg-config", "pkgconf")):
            with self.subTest(binary=binary):
                hidden = self.root / binary
                (self.bin / binary).rename(hidden)
                try:
                    result = self.run_check()
                finally:
                    hidden.rename(self.bin / binary)
                self.assertEqual(result.returncode, 1)
                self.assertIn("Missing build dependency: " + binary + ". Package: " + package + ".", result.stdout)

    def test_compiler_arguments(self):
        result = self.run_check(CC="cc -O2")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)

    def test_quoted_compiler_arguments_are_literal(self):
        arguments = self.root / "compiler-args"
        sentinel = self.root / "must-not-exist"
        self.tool("compiler tools", "printf '%s\\n' \"$@\" > \"$CC_ARGS\"\n/bin/cat >/dev/null")
        for quote in ("'", '"'):
            with self.subTest(quote=quote):
                cc = (quote + str(self.bin / "compiler tools") + quote
                      + " '-DNAME=hello world' '$(touch " + str(sentinel) + ")'")
                result = self.run_check(CC=cc, CC_ARGS=str(arguments))
                self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                self.assertEqual(arguments.read_text().splitlines(),
                                 ["-DNAME=hello world", "$(touch " + str(sentinel) + ")",
                                  "-E", "-x", "c", "-"])
                self.assertFalse(sentinel.exists())

    def test_unterminated_compiler_quote_is_rejected(self):
        result = self.run_check(CC="'cc")
        self.assertEqual(result.returncode, 1)
        self.assertIn("unterminated quote", result.stdout)

    def test_vulkan_metadata_without_headers(self):
        result = self.run_check(HIDE_HEADER="vulkan/vulkan.h")
        self.assertEqual(result.returncode, 1)
        self.assertIn("C header vulkan/vulkan.h (missing or unusable). Package: vulkan-headers.", result.stdout)
        self.assertNotIn("pkg-config module vulkan", result.stdout)

    def test_optional_binaries_warn_without_blocking_build(self):
        for binary, package in (("ffmpeg", "ffmpeg"), ("ffprobe", "ffmpeg"),
                                ("clang-format", "clang")):
            with self.subTest(binary=binary):
                hidden = self.root / binary
                (self.bin / binary).rename(hidden)
                try:
                    result = self.run_check()
                finally:
                    hidden.rename(self.bin / binary)
                self.assertEqual(result.returncode, 0)
                self.assertIn(binary + " unavailable", result.stdout)
                self.assertIn("Package: " + package + ".", result.stdout)

    def test_missing_python_module_warns(self):
        result = self.run_check(HIDE_PYTHON="jeepney")
        self.assertEqual(result.returncode, 0)
        self.assertIn("Python module jeepney unavailable", result.stdout)
        self.assertIn("Package: python-jeepney.", result.stdout)

    def test_missing_python_warns(self):
        (self.bin / "python3").unlink()
        result = self.run_check()
        self.assertEqual(result.returncode, 0)
        self.assertIn("python3 unavailable", result.stdout)
        self.assertIn("Package: python.", result.stdout)

    def test_missing_qml_module_warns(self):
        (self.root / "qml/org/kde/layershell/qmldir").unlink()
        result = self.run_check()
        self.assertEqual(result.returncode, 0)
        self.assertIn("QML module org/kde/layershell unavailable", result.stdout)
        self.assertIn("Package: layer-shell-qt.", result.stdout)


if __name__ == "__main__":
    unittest.main()
