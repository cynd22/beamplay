"""A strict object comparison must include data in every split C file.

This executes the unmodified tool in a tiny disposable git repository. It
compiles only three trivial C files; it never builds the player or uses a GPU.
"""
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest


class SplitDataComparison(unittest.TestCase):
    def test_strict_comparison_rejects_changed_data_in_second_c_file(self):
        self.compare_case("data", 1)

    def test_changed_data_relocation_is_rejected(self):
        self.compare_case("relocation", 1)

    def test_added_object_is_rejected(self):
        self.compare_case("added", 1)

    def test_removed_object_is_rejected(self):
        self.compare_case("removed", 1)

    def test_unchanged_objects_still_pass(self):
        self.compare_case("unchanged", 0)

    def compare_case(self, change, expected):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder) / "repo"
            present = root / "beamplay/internal/present"
            gpu = root / "beamplay/internal/gpu"
            scripts = root / "beamplay/tools"
            for directory in (present, gpu, scripts):
                directory.mkdir(parents=True)
            tool = scripts / "objcode_compare.py"
            shutil.copyfile(Path(__file__).with_name("objcode_compare.py"), tool)
            (present / "native.c").write_text("int native(void) { return 1; }\n")
            (present / "helper.c").write_text("static volatile int setting = 7;\nint helper(void) { return setting; }\n")
            (gpu / "shim.c").write_text("int shim(void) { return 1; }\n")
            if change == "relocation":
                (present / "helper.c").write_text(
                    "extern int first(void), second(void);\n"
                    "int (*volatile selected)(void) = first;\n"
                    "int helper(void) { return selected(); }\n")
                (present / "native.c").write_text(
                    "int native(void) { return 1; }\n"
                    "int first(void) { return 7; } int second(void) { return 8; }\n")
            def git(*args):
                return subprocess.run(["git", "-C", str(root), *args], check=True, capture_output=True)
            git("init", "-q")
            git("add", ".")
            git("-c", "user.name=fixture", "-c", "user.email=fixture@localhost", "commit", "-qm", "before")
            if change == "data":
                (present / "helper.c").write_text("static volatile int setting = 8;\nint helper(void) { return setting; }\n")
            elif change == "relocation":
                helper = present / "helper.c"
                helper.write_text(helper.read_text().replace("= first;", "= second;"))
            elif change == "added":
                (present / "extra.c").write_text("static int unused;\n")
                git("add", ".")
            elif change == "removed":
                (present / "helper.c").unlink()
            else:
                # Source line/debug metadata may change without code/data.
                helper = present / "helper.c"
                helper.write_text(helper.read_text().replace("int helper", "// comment\nint helper"))
            log = Path(folder) / "build.log"
            log.write_text("WORK=/tmp/unused\ncc -g -O2 -fPIC -o /tmp/unused.o -c native.c\n"
                           "cc -g -O2 -fPIC -o /tmp/unused.o -c shim.c\n")
            proof = Path(folder) / "proof"
            result = subprocess.run([sys.executable, "-I", str(tool), "HEAD", "--log", str(log),
                                     "--out", str(proof)], text=True, capture_output=True, timeout=20)
            if change == "data":
                # Prove the generated objects actually have different behaviour.
                caller = Path(folder) / "caller.c"
                caller.write_text("int helper(void); int main(void) { return helper(); }\n")
                answers = []
                for side in ("before", "after"):
                    executable = Path(folder) / side
                    subprocess.run(["cc", str(caller), str(proof / f"present-{side}-helper.o"),
                                    "-o", str(executable)], check=True, capture_output=True)
                    answers.append(subprocess.run([str(executable)]).returncode)
                self.assertEqual(answers, [7, 8])
            self.assertEqual(result.returncode, expected, result.stdout + result.stderr)


if __name__ == "__main__":
    unittest.main()
