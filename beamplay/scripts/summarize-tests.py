#!/usr/bin/env python3
"""Summarise go test -json without counting parent tests twice."""
import json
import os
import re
import sys

GPU_REASON = "BEAMPLAY_NO_GPU=1: GPU device required"
SOCKET_REASON = "BEAMPLAY_NO_GPU=1: local sockets excluded from worker tier"

def summarize(paths):
    failed = False
    for path in paths:
        cases, output, packages = {}, {}, []
        with open(path, encoding="utf-8") as source:
            for line in source:
                try:
                    event = json.loads(line)
                except json.JSONDecodeError:
                    print(line, end="")
                    failed = True
                    continue
                package, test = event.get("Package", ""), event.get("Test")
                key = (package, test)
                if event["Action"] == "output":
                    output.setdefault(key, []).append(event["Output"])
                if test and event["Action"] in {"pass", "fail", "skip"}:
                    cases[key] = event["Action"]
                elif not test and event["Action"] in {"pass", "fail", "skip"}:
                    packages.append((package, event))
        parents = {(pkg, name.rsplit("/", 1)[0]) for pkg, name in cases if "/" in name}
        leaves = {key: action for key, action in cases.items() if key not in parents}
        ran = sum(action != "skip" for action in leaves.values())
        skipped = sum(action == "skip" for action in leaves.values())
        def resource_count(reason):
            return sum(action == "skip" and reason in "".join(output.get(key, []))
                       for key, action in leaves.items())
        # A child may be expected to fail, but a checker report must never be
        # swallowed by such a test. Preserve its entire captured trace.
        failed_packages = {pkg for pkg, event in packages if event["Action"] == "fail"}
        for key, lines in output.items():
            diagnostic = "".join(lines)
            if re.search(r"ERROR: (?:Address|Leak)Sanitizer:|:\d+:\d+: runtime error:", diagnostic):
                failed = True
                if key[0] not in failed_packages:
                    print(diagnostic, end="")
        if os.environ.get("BEAMPLAY_SANITIZE") == "1":
            for key, action in leaves.items():
                if action == "skip":
                    print(f"skip {key[0]}/{key[1]}:")
                    print("".join(output.get(key, [])), end="")
        for package, event in packages:
            print(f"{event['Action']:4} {package} {event.get('Elapsed', 0):.3f}s")
            if event["Action"] == "fail":
                failed = True
                for (pkg, _), lines in output.items():
                    if pkg == package:
                        print("".join(lines), end="")
        if not packages:
            print("No package results received")
            failed = True
        print(f"{path.rsplit('/', 1)[-1]}: {ran} ran, {skipped} skipped "
              f"({resource_count(GPU_REASON)} GPU, {resource_count(SOCKET_REASON)} local sockets, "
              f"{resource_count('BEAMPLAY_SANITIZE=1:')} sanitizer; "
              "leaf tests/subtests, parents excluded)")
    return failed

if __name__ == "__main__":
    sys.exit(summarize(sys.argv[1:]))
