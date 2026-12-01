"""Mutation check for task 015.

Usage: uv run --no-project python mutation-check.py <volcano-worktree> <mutations.json> '<go test -run pattern>'

Applies each mutation of the JSON file to the worktree in turn, runs the named
tests of pkg/scheduler/actions/allocate, prints which of them fail, and restores
the file. A mutation that no test notices is reported as SURVIVED and makes the
script exit with status 1. The worktree is left as it was found.

mutations.json: [{"name": ..., "file": <path in the worktree>, "old": ..., "new": ...}, ...]
Each "old" must occur exactly once in its file. A mutation with "equivalent": true
is expected to go unnoticed (its name says why) and does not count as a survivor;
if a test does notice it, the tests that fail are listed like for any other.
A mutation with "uncovered": true is not equivalent, and is known to go
unnoticed: its name says in which case it would show. It is listed as NOT
COVERED and does not count as a survivor either.
A mutation can name another "package" (as go test takes it, for example
"./pkg/scheduler/framework/") and the "pattern" of the tests to run there.
"""

import atexit
import json
import os
import pathlib
import re
import shutil
import signal
import subprocess
import sys
import tempfile
import time

# A mutation is applied in place. When the script is terminated, the handler
# turns the signal into an exit, so that the file is restored on the way out.
for _signal in (signal.SIGTERM, signal.SIGHUP, signal.SIGINT):
    signal.signal(_signal, lambda number, frame: sys.exit(f"terminated by signal {number}; the mutated file is restored"))

# Host resource limits (workspace AGENTS.md): a hard memory cap for every test
# this script runs, and bounded build and test parallelism.
if not os.environ.get("VC015_CAPPED"):
    os.environ["VC015_CAPPED"] = "1"
    os.execvp("systemd-run", ["systemd-run", "--scope", "-q", "-p", "MemoryMax=" + os.environ.get("VC015_MEMORY_MAX", "16G"),
                              "-p", "MemorySwapMax=0", "--", sys.executable, *sys.argv])
os.environ.setdefault("GOFLAGS", "-p=4")
os.environ.setdefault("GOMAXPROCS", "8")

# The root disk (workspace AGENTS.md): every mutation compiles and links its own
# test binary, and a run of 200 mutations adds tens of gigabytes to the Go build
# cache, which Go only trims after days (on 2026-11-30 the cache had reached
# 349 GB and the disk was full). The mutated builds therefore use a build cache
# of their own, which is deleted when the script ends. It starts as a copy-free
# empty cache: the first build compiles the dependencies once (a few minutes).
# VC015_SHARED_GOCACHE=1 keeps the shared cache.
subprocess.run([str(pathlib.Path(__file__).resolve().parent / "disk-guard.sh")], check=True)
if not os.environ.get("VC015_SHARED_GOCACHE"):
    _scratch = pathlib.Path(os.environ.get("VC015_GOCACHE_DIR", "/var/tmp"))
    for _stale in _scratch.glob("vc015-mutation-gocache-*"):
        # Left by a run that was killed (the memory cap sends SIGKILL).
        if time.time() - _stale.stat().st_mtime > 6 * 3600:
            shutil.rmtree(_stale, ignore_errors=True)
    _cache = tempfile.mkdtemp(prefix="vc015-mutation-gocache-", dir=_scratch)
    os.environ["GOCACHE"] = _cache
    atexit.register(shutil.rmtree, _cache, ignore_errors=True)
worktree = pathlib.Path(sys.argv[1]).resolve()
mutations = json.loads(pathlib.Path(sys.argv[2]).read_text())
pattern = sys.argv[3]
package = "./pkg/scheduler/actions/allocate/"


def run_tests(package=package, pattern=pattern):
    result = subprocess.run(["go", "test", package, "-run", pattern, "-count=1"], cwd=worktree, capture_output=True, text=True)
    output = result.stdout + result.stderr
    failed = re.findall(r"^\s*--- FAIL: (\S+)", output, flags=re.M)
    broken = [line for line in output.splitlines() if re.search(r"\.go:\d+:\d+: ", line)]
    return result.returncode, failed, broken


targets = sorted({(m.get("package", package), m.get("pattern", pattern)) for m in mutations} | {(package, pattern)})
for target in targets:
    code, failed, broken = run_tests(*target)
    if code != 0:
        sys.exit(f"the tests must pass before mutating: {failed or broken}")
    print(f"unmutated: all tests of {target[0]} matching {target[1]!r} pass")

survived = 0
for mutation in mutations:
    path = worktree / mutation["file"]
    original = path.read_text()
    if original.count(mutation["old"]) != 1:
        sys.exit(f"{mutation['name']}: expected exactly one occurrence of the old text in {mutation['file']}")
    try:
        path.write_text(original.replace(mutation["old"], mutation["new"]))
        code, failed, broken = run_tests(mutation.get("package", package), mutation.get("pattern", pattern))
    finally:
        path.write_text(original)
    print(f"\n### {mutation['name']}")
    if broken:
        print("  does not compile:")
        for line in broken[:5]:
            print(f"    {line}")
        survived += 1
    elif code == 0 and mutation.get("equivalent"):
        print("  no test failed, as expected: the mutation is marked equivalent")
    elif code == 0 and mutation.get("uncovered"):
        print("  NOT COVERED: no test failed, as recorded: the mutation is marked uncovered")
    elif code == 0:
        print("  SURVIVED: no test failed")
        survived += 1
    else:
        for name in failed:
            print(f"  fails: {name}")

code = 0
for target in targets:
    target_code, failed, broken = run_tests(*target)
    if target_code != 0:
        code = target_code
        print(f"\nrestored: TESTS FAIL in {target[0]}: {failed or broken}")
if code == 0:
    print("\nrestored: all tests pass")
sys.exit(1 if survived or code != 0 else 0)
