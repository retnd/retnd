#!/usr/bin/env python3
# ruff: noqa: E501
from __future__ import annotations

import importlib
import re
import subprocess
import sys
import tempfile
from contextlib import ExitStack, contextmanager
from pathlib import Path
from typing import Any, Iterator
from unittest import mock

SCRIPTS = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(SCRIPTS))

from bdtools import architecture as arch  # noqa: E402
from bdtools import harness  # noqa: E402
from bdtools.tests import testkit  # noqa: E402

REPO = SCRIPTS.parent
MODULE = "example.com/retnd/core"
NAMES = ("core_readers", "check_core_provider_readers", "run_core_tests")


def load(name: str) -> Any:
    try:
        return importlib.import_module(f"bdtools.architecture.{name}")
    except ImportError:
        return None


def go_file(directory: Path, name: str, source: str) -> None:
    directory.mkdir(parents=True, exist_ok=True)
    (directory / name).write_text(source, encoding="utf-8")


def tree(files: dict[str, str], listed: str) -> Path:
    root = Path(tempfile.mkdtemp(prefix="core-readers."))
    for relative, source in files.items():
        go_file(root / "core" / Path(relative).parent, Path(relative).name, source)
    (root / "scripts" / "architecture").mkdir(parents=True)
    (root / "scripts" / "architecture" / "core-provider-readers.txt").write_text(listed, encoding="utf-8")
    return root


READS = 'package x\n\nvar dir = strings.Join([]string{"apps", "generic"}, "/")\n'
CLEAN = 'package x\n\nvar dir = "docs/reference"\n'


def main() -> int:
    suite = testkit.Suite("core provider readers")
    readers, guard, runner = (load(name) for name in NAMES)
    for name, module in zip(NAMES, (readers, guard, runner)):
        suite.check(module is not None, f"A bdtools.architecture.{name} exists", f"A bdtools.architecture.{name} does not exist")
    if None in (readers, guard, runner):
        return suite.finish()

    source = (
        "package x\n"
        '// a comment naming "apps/<provider>/" reads nothing\n'
        '/* and "distribution" in a block comment */\n'
        'var a = strings.Join([]string{"apps", "generic"}, "/")\n'
        'var b = "apps/common/webhost"\n'
        'var c = filepath.Join("..", "..", "distribution", "packaging")\n'
        'var d = "../../apps"\n'
        'var e = "/mnt/tank/apps/postgres/data"\n'
        'var f = "toContractBackupSet drops apps/common/webhost"\n'
        "var g = `apps`\n"
        "var h = 'a'\n"
        'var i = "/apps/generic/compose.yaml"\n'
        'var j = "./apps/generic"\n'
        'var k = fmt.Sprintf("%s/apps/%s", root, name)\n'
        'var l = "%s/distribution"\n'
        'var m = "/var/lib/apps/x"\n'
        'var n = "a note about apps and distribution"\n'
    )
    found = [(line, text) for line, text in readers.provider_literals(source)]
    suite.check(found == [(4, "apps"), (5, "apps/common/webhost"), (6, "distribution"), (7, "../../apps"), (10, "apps"),
                     (12, "/apps/generic/compose.yaml"), (13, "./apps/generic"), (14, "%s/apps/%s"), (15, "%s/distribution")],
                "B the scanner reads path elements and prefixes, and skips comments, absolute paths and prose",
                "B the scanner reads the wrong literals", str(found))
    suite.check(readers.uses_marker("testenv.SkipIfCoreWithoutApps(t)") and readers.uses_marker("os.Getenv(testenv.CoreWithoutAppsEnv)")
                and not readers.uses_marker('// SkipIfCoreWithoutApps in a comment\nvar x = 1'),
                "B the without-apps marker counts as a reader outside a comment",
                "B the without-apps marker is read wrongly")

    walker = (
        "package x\n\n"
        "func root(t *testing.T) string {\n"
        "\tdir, _ := filepath.Abs(\".\")\n"
        "\tfor {\n"
        '\t\tif _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {\n'
        "\t\t\treturn filepath.Dir(dir)\n"
        "\t\t}\n"
        "\t\tdir = filepath.Dir(dir)\n"
        "\t}\n"
        "}\n\n"
        "func scan(t *testing.T) { _ = filepath.WalkDir(root(t), nil) }\n"
    )
    lister = 'package x\n\nvar all, _ = os.ReadDir(filepath.Join("..", "..", ".."))\n'
    docs_only = 'package x\n\nvar p = filepath.Join("..", "..", "..", "docs", "x.md")\n\nvar b, _ = os.ReadFile(p)\n'
    own_walk = 'package x\n\nfunc scan() { _ = filepath.WalkDir(".", nil) }\n'
    found_walk = readers.scan(Path(tree({"internal/w/w_test.go": walker, "internal/l/l_test.go": lister,
                                         "internal/d/d_test.go": docs_only, "internal/o/o_test.go": own_walk}, "") / "core"))
    suite.check(sorted(found_walk) == ["internal/l", "internal/w"],
                "B a walk or listing from a root outside core is a reader, reading a file there or walking one's own directory is not",
                "B the scanner reads root walks wrongly", str(sorted(found_walk)))
    suite.check(found_walk.get("internal/w", [(0, 0, "")])[0][1] == 6,
                "B the root walk is reported at the line that names its marker", "B the root walk is reported at the wrong line", str(found_walk))

    listed = "service | reads distribution/packaging/canonical.json\n"
    root = tree({"service/a_test.go": READS, "internal/other/b_test.go": CLEAN}, listed)
    suite.check(guard.problems(root) == [], "C a reader named in the list passes", "C a listed reader was refused", str(guard.problems(root)))

    root = tree({"service/a_test.go": READS, "internal/walker/w_test.go": walker}, listed)
    named = guard.problems(root)
    suite.check(len(named) == 1 and "core/internal/walker/w_test.go:6" in named[0] and "walk" in named[0],
                "C a package that walks the repository from its root outside the list is named, with its line",
                "C a repository-root walk outside the list was not named", str(named))
    root = tree({"service/a_test.go": READS, "internal/walker/w_test.go": walker}, listed + "internal/walker | walks the repository from its root\n")
    suite.check(guard.problems(root) == [], "C a listed root walker passes without naming apps/ at all",
                "C a listed root walker was refused", str(guard.problems(root)))

    root = tree({"service/a_test.go": READS, "internal/other/b_test.go": READS}, listed)
    named = guard.problems(root)
    suite.check(len(named) == 1 and "core/internal/other/b_test.go:3" in named[0] and "core-provider-readers.txt" in named[0],
                "C a core file that starts reading the provider tree outside the list is named, with its line",
                "C a new reader outside the list was not named", str(named))

    root = tree({"service/a_test.go": CLEAN}, listed)
    named = guard.problems(root)
    suite.check(len(named) == 1 and "service" in named[0] and "no longer" in named[0],
                "C a listed package that no longer reads the provider tree is named, so the list cannot rot",
                "C a stale entry was not named", str(named))

    root = tree({"service/a_test.go": READS}, "service\n")
    suite.check(any("reason" in p for p in guard.problems(root)),
                "C an entry with no reason is refused", "C an entry with no reason was accepted")

    root = tree({"service/a_test.go": READS}, "nowhere | gone\nservice | reads it\n")
    suite.check(any("nowhere" in p for p in guard.problems(root)),
                "C an entry naming a directory that is not in core is refused", "C an entry for a missing directory was accepted")

    scanned_real = readers.scan(REPO / "core")
    suite.check({"internal/transport/rclone", "internal/retention", "internal/alert"} <= set(scanned_real),
                "C the three packages that read apps/ by walking the repository from its root are seen on the real tree",
                "C a package that walks the repository from its root is invisible to the scanner", str(sorted(scanned_real)))
    real = guard.problems(REPO)
    suite.check(real == [], "C the real tree: the list names every core package that reads the provider tree, and only those",
                "C the real tree and the list disagree", "\n".join(real))

    paths = [MODULE, *(f"{MODULE}/{p}" for p in (
        "internal/a", "internal/backupengine/kopia", "service", "tests/machinegate/sub"))]
    real_pkgs, deletion_pkgs = runner.split_packages(MODULE, paths, {"service": "r"}, "")
    suite.check(real_pkgs == ["./service"] and deletion_pkgs == [".", "./internal/a", "./internal/backupengine/kopia", "./service", "./tests/machinegate/sub"],
                "D every package runs in the deletion tree, and the readers run in the real tree as well",
                "D the split is wrong", f"{real_pkgs} {deletion_pkgs}")
    kopia_real, kopia = runner.split_packages(MODULE, paths, {"service": "r"}, "core-kopia")
    rest_real, rest = runner.split_packages(MODULE, paths, {"service": "r"}, "core-rest")
    suite.check(kopia_real == [] and kopia == ["./internal/backupengine/kopia"]
                and rest_real == ["./service"] and "./internal/backupengine/kopia" not in rest and "./internal/a" in rest
                and "./service" in rest,
                "D the core-kopia and core-rest shards keep their halves of both lists",
                "D the shards do not split both lists", f"{kopia_real} {kopia} {rest_real} {rest}")
    both = runner.split_packages(MODULE, paths, {"internal/a": "r", "service": "r"}, "")
    suite.check(both[0] == ["./internal/a", "./service"] and both[1].count("./internal/a") == 1,
                "D a reader is in both lists, once in each", "D a reader is missing from one of the two lists", str(both))

    calls: list[tuple[list[str], dict[str, Any]]] = []

    def record(argv: Any, **kwargs: Any) -> subprocess.CompletedProcess[str]:
        calls.append((list(argv), kwargs))
        return subprocess.CompletedProcess(argv, 0, "", "")

    scratch = Path(tempfile.mkdtemp(prefix="core-readers-tree."))
    (scratch / "apps").mkdir()
    (scratch / "core").mkdir()

    @contextmanager
    def fake_worktree(_root: Any = ".") -> Iterator[Path]:
        yield scratch

    def run_with(dirty: bool) -> int:
        calls.clear()
        with ExitStack() as patches:
            patches.enter_context(mock.patch.object(runner, "tree_is_dirty", return_value=dirty))
            patches.enter_context(mock.patch.object(runner, "module_path", return_value=MODULE))
            patches.enter_context(mock.patch.object(arch, "worktree", fake_worktree))
            patches.enter_context(mock.patch.object(harness, "sh", record))
            status = int(runner.run(REPO, "", paths))
        return status

    status = run_with(False)
    tests = [(argv, kw) for argv, kw in calls if argv[:2] == ["go", "test"]]
    removals = [argv for argv, _ in calls if argv[:2] == ["rm", "-rf"]]
    suite.check(status == 0 and len(tests) == 2, "E a clean tree runs core's tests twice at most: readers, then the rest",
                "E a clean tree does not run the two lists", f"status {status}, {len(tests)} go test calls")
    if len(tests) == 2:
        first, second = tests
        suite.check(first[0][:5] == ["go", "test", "-race", "-timeout", "45m"] and first[0][5:] == ["./service"]
                    and Path(first[1]["cwd"]) == REPO / "core" and "RETND_CORE_WITHOUT_APPS" not in first[1]["env"],
                    "E the readers run under -race in the real tree, without the without-apps marker",
                    "E the readers do not run in the real tree under -race", str(first))
        suite.check(second[0][:5] == ["go", "test", "-race", "-timeout", "45m"] and second[0][5:] == deletion_pkgs
                    and Path(second[1]["cwd"]) == scratch / "core" and second[1]["env"]["RETND_CORE_WITHOUT_APPS"] == "1"
                    and second[1]["env"]["GOWORK"] == "off",
                    "E the rest run under -race in the deletion tree, with the marker and GOWORK=off",
                    "E the rest do not run in the deletion tree under -race", str(second))
    suite.check(removals == [["rm", "-rf", str(scratch / "apps")]],
                "E apps/ is what the deletion tree loses", "E the deletion tree does not delete apps/", str(removals))

    status = run_with(True)
    tests = [(argv, kw) for argv, kw in calls if argv[:2] == ["go", "test"]]
    suite.check(status == harness.EXIT_CANNOT_RUN and len(tests) == 2 and all(Path(kw["cwd"]) == REPO / "core" for _, kw in tests)
                and tests[0][0][5:] == ["./service"] and tests[1][0][5:] == [p for p in deletion_pkgs if p != "./service"]
                and not [c for c in calls if c[0][:2] == ["rm", "-rf"]],
                "E a dirty tree runs every package once in the working tree and says INCOMPLETE, never ok",
                "E a dirty tree is treated like a clean one, or reads as ok", f"status {status}")

    ugos = (SCRIPTS / "bdtools" / "architecture" / "verify_ugos_removable.py").read_text(encoding="utf-8")
    suite.check('["go", "test", "./..."]' not in ugos and "core_readers" in ugos and '"build"' in ugos and '"vet"' in ugos,
                "F the ugos check builds and vets all of core, and runs only the packages that read apps/",
                "F the ugos check still reruns core's whole suite")
    without_apps = (SCRIPTS / "bdtools" / "architecture" / "verify_core_without_apps.py").read_text(encoding="utf-8")
    suite.check('"test"' not in without_apps and '"vet"' in without_apps,
                "F the without-apps check builds and vets, and leaves core's tests to the one run",
                "F the without-apps check still runs core's tests")

    gate = (SCRIPTS / "ci-local.sh").read_text(encoding="utf-8")
    step = gate.split("gate_seg_core_test() {")[1].split("\n}\n")[0]
    suite.check("scripts/architecture/run-core-tests.sh" in step and "go test -race -timeout 45m $(" not in step and "grep -vE '/(tests/(" in step,
                "G the core test step is the one run, not a real-tree go test over every package",
                "G the core test step still runs every package in the real tree")
    suite.check(re.search(r"^\s*bash scripts/architecture/check-core-provider-readers\.sh$", gate, re.M) is not None,
                "G the gate runs the guard that keeps the list honest", "G the gate never runs the guard")
    for shim in ("run-core-tests", "check-core-provider-readers"):
        text = (SCRIPTS / "architecture" / f"{shim}.sh").read_text(encoding="utf-8") if (SCRIPTS / "architecture" / f"{shim}.sh").is_file() else ""
        suite.check("exec python3" in text, f"G scripts/architecture/{shim}.sh is the exec shim every check here has",
                    f"G scripts/architecture/{shim}.sh does not exist")
    return suite.finish()


if __name__ == "__main__":
    sys.exit(main())
