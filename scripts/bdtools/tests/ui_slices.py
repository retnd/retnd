#!/usr/bin/env python3
from __future__ import annotations

import json
import random
import re
import sys
import tempfile
from collections.abc import Iterator
from contextlib import contextmanager
from pathlib import Path
from typing import Any

SCRIPTS = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(SCRIPTS))

from bdtools.tests import testkit  # noqa: E402

REPO = SCRIPTS.parent
TOOL = SCRIPTS / "bdtools" / "e2e" / "ui_slices.py"
E2E_DIR = REPO / "ui" / "shared" / "e2e"
MANIFEST = SCRIPTS / "release" / "gate-shards.txt"
EXPECTED_SLICES = 4
SLICE_LIMIT_S = 25 * 60
TIMINGS = "MARS_SPEC_SECONDS_2026_12_19"
OUTSIDE_PLAYWRIGHT_S = 90


def tool(*args: str) -> tuple[str, int]:
    return testkit.run([sys.executable, str(TOOL), *args])


def spec_report(files: dict[str, list[str]], nested: bool = False) -> dict[str, Any]:
    suites = []
    for name, statuses in files.items():
        specs = [
            {"title": f"case {n}", "file": name, "tests": [{"status": status}]} for n, status in enumerate(statuses)
        ]
        if nested:
            suites.append(
                {"title": name, "file": name, "specs": [], "suites": [{"title": "group", "file": name, "specs": specs}]}
            )
        else:
            suites.append({"title": name, "file": name, "specs": specs})
    return {"suites": suites}


def write_json(path: Path, value: object) -> Path:
    path.write_text(json.dumps(value))
    return path


def make_dir(root: Path, names: list[str]) -> Path:
    e2e = root / "e2e"
    e2e.mkdir()
    for name in names:
        (e2e / name).write_text("")
    return e2e


@contextmanager
def timed(namespace: dict[str, Any], table: dict[str, int]) -> Iterator[None]:
    saved = namespace.get(TIMINGS)
    namespace[TIMINGS] = table
    try:
        yield
    finally:
        if saved is None:
            del namespace[TIMINGS]
        else:
            namespace[TIMINGS] = saved


def weighted_cases(suite: testkit.Suite) -> None:
    from bdtools.e2e import ui_slices

    live = vars(ui_slices)
    rng = random.Random(1672)
    broken: list[str] = []
    for count in range(1, 9):
        for total in range(0, 41):
            names = [f"{2000 + k}-timed-{k}.spec.ts" for k in range(total)]
            table = {name: rng.randint(1, 240) for name in names}
            shuffled = names[:]
            rng.shuffle(shuffled)
            with timed(live, table):
                slices = [ui_slices.partition(names, i, count) for i in range(1, count + 1)]
                again = [ui_slices.partition(shuffled, i, count) for i in range(1, count + 1)]
            flat = [name for part in slices for name in part]
            if sorted(flat) != sorted(names) or len(set(flat)) != len(flat):
                broken.append(f"n={count} files={total}: a file is missing or in two slices")
            if slices != again:
                broken.append(f"n={count} files={total}: the slices depend on the order the files came in")
            loads = [sum(table[name] for name in part) for part in slices]
            if total and max(loads) - min(loads) > max(table.values()):
                broken.append(f"n={count} files={total}: slice seconds {loads} spread wider than the heaviest file")
    suite.check(
        not broken,
        "W1 with timings, every file is in one slice, the order the files come in changes nothing, "
        "and no slice is more than the heaviest file over the lightest",
        "W1 the timed partition is wrong",
        "\n".join(broken[:10]),
    )
    heavy = {"a.spec.ts": 600, **{f"{c}.spec.ts": 10 for c in "bcdefg"}}
    with timed(live, heavy):
        alone = [ui_slices.partition(sorted(heavy), i, 2) for i in (1, 2)]
    suite.assert_eq(
        "W2 a file heavier than all the others together sits in a slice of its own",
        "a.spec.ts | b.spec.ts c.spec.ts d.spec.ts e.spec.ts f.spec.ts g.spec.ts",
        " | ".join(" ".join(part) for part in alone),
    )
    mixed = {"x.spec.ts": 100, "y.spec.ts": 300, "z.spec.ts": 0}
    with timed(live, mixed):
        parts = [ui_slices.partition(["u.spec.ts", *mixed], i, 2) for i in (1, 2)]
    suite.assert_eq(
        "W3 a file with no timing costs the mean of the timed files that ran a test, and a timed 0 costs nothing",
        "y.spec.ts z.spec.ts | u.spec.ts x.spec.ts",
        " | ".join(" ".join(part) for part in parts),
    )


def partition_cases(suite: testkit.Suite) -> None:
    try:
        from bdtools.e2e import ui_slices
    except ImportError as err:
        suite.bad("P0 scripts/bdtools/e2e/ui_slices.py is importable", str(err))
        return
    rng = random.Random(1672)
    broken: list[str] = []
    for count in range(1, 9):
        for total in range(0, 41):
            names = [f"{1000 + k}-case-{k}.spec.ts" for k in range(total)]
            shuffled = names[:]
            rng.shuffle(shuffled)
            slices = [ui_slices.partition(shuffled, i, count) for i in range(1, count + 1)]
            flat = [name for part in slices for name in part]
            if sorted(flat) != sorted(names):
                broken.append(f"n={count} files={total}: the slices do not add up to the files")
            if len(set(flat)) != len(flat):
                broken.append(f"n={count} files={total}: a file sits in two slices")
            if total and max(map(len, slices)) - min(map(len, slices)) > 1:
                broken.append(f"n={count} files={total}: slice sizes differ by more than one")
            if any(part != sorted(part) for part in slices):
                broken.append(f"n={count} files={total}: a slice is not in name order")
    suite.check(
        not broken,
        "P1 for every n from 1 to 8 and 0 to 40 untimed files each file is in exactly one slice",
        "P1 partition is wrong",
        "\n".join(broken[:10]),
    )
    weighted_cases(suite)
    names = ["b.spec.ts", "a.spec.ts", "c.spec.ts", "d.spec.ts", "e.spec.ts"]
    suite.assert_eq(
        "P2 untimed files go round in name order: slice 1 of 2 takes the 1st, 3rd and 5th",
        "a.spec.ts c.spec.ts e.spec.ts",
        " ".join(ui_slices.partition(names, 1, 2)),
    )
    suite.assert_eq(
        "P2 and slice 2 of 2 takes the 2nd and 4th",
        "b.spec.ts d.spec.ts",
        " ".join(ui_slices.partition(names, 2, 2)),
    )
    for bad in (0, 3, -1):
        try:
            ui_slices.partition(names, bad, 2)
        except ValueError:
            suite.ok(f"P3 slice {bad} of 2 is refused")
        else:
            suite.bad(f"P3 slice {bad} of 2 is refused")
    for text, label in (
        ("static\nui-browser-1\nui-browser-3\n", "a gap in the numbers"),
        ("static\nui-browser-selftest\n", "no slice at all"),
        ("ui-browser-1\nui-browser-1\n", "a repeated slice"),
        ("ui-browser-0\nui-browser-1\n", "a slice 0"),
        ("ui-browser-01\n", "a zero-padded number"),
    ):
        try:
            ui_slices.slice_numbers(text)
        except ValueError:
            suite.ok(f"P4 a manifest with {label} is refused")
        else:
            suite.bad(f"P4 a manifest with {label} is refused")
    suite.assert_eq(
        "P5 slices are read from the manifest lines ui-browser-<digits> and nothing else",
        "1 2 3",
        " ".join(
            map(
                str,
                ui_slices.slice_numbers(
                    "static\nui-browser-1\n# ui-browser-9\nui-browser-2\n"
                    "ui-browser-selftest\nui-browser-3\nui-browser\n"
                ),
            )
        ),
    )
    paths = ("/w/e2e/b.spec.ts", "/w/e2e/ab.spec.ts", "/w/e2e/b.spec.ts.orig", "/w/e2e/bxspec.ts")
    suite.assert_eq(
        "P6 a slice pattern matches its own file, not one that ends or starts with its name or differs at a dot",
        "/w/e2e/b.spec.ts",
        " ".join(p for p in paths if re.search(ui_slices.pattern("b.spec.ts"), p, re.IGNORECASE)),
    )


def real_tree_cases(suite: testkit.Suite) -> None:
    out, status = tool("numbers")
    suite.assert_eq(
        "R1 the manifest has the slices 1 to 4",
        " ".join(map(str, range(1, EXPECTED_SLICES + 1))),
        " ".join(out.split()),
    )
    suite.assert_eq("R1 numbers exits 0", "0", str(status))
    manifest = MANIFEST.read_text().splitlines()
    suite.check(
        "ui-browser-selftest" in manifest,
        "R2 the self-test is its own shard",
        "R2 the manifest has no ui-browser-selftest shard",
    )
    suite.check(
        "ui-browser" not in manifest,
        "R2 and the one big ui-browser shard is gone",
        "R2 the manifest still has the ui-browser shard",
    )
    on_disk = sorted(str(p.relative_to(E2E_DIR)) for p in E2E_DIR.rglob("*.spec.ts") if "node_modules" not in p.parts)
    suite.check(len(on_disk) > 100, f"R3 the tree has {len(on_disk)} spec files", "R3 found no spec files to partition")
    seen: dict[str, int] = {}
    for i in range(1, EXPECTED_SLICES + 1):
        out, status = tool("files", str(E2E_DIR), str(i))
        files = out.split()
        suite.check(
            status == 0 and bool(files), f"R4 slice {i} lists {len(files)} files", f"R4 slice {i} lists no files", out
        )
        for name in files:
            seen[name] = seen.get(name, 0) + 1
    budget_cases(suite, seen)
    twice = sorted(name for name, n in seen.items() if n != 1)
    suite.check(not twice, "R5 no spec file is in two slices", "R5 a spec file is in two slices", "\n".join(twice[:10]))
    suite.assert_eq("R5 the slices together are every spec file on disk", "\n".join(on_disk), "\n".join(sorted(seen)))
    universe = sorted(str(p) for p in E2E_DIR.rglob("*.ts") if "node_modules" not in p.parts)
    loose: list[str] = []
    for i in range(1, EXPECTED_SLICES + 1):
        out, _ = tool("patterns", str(E2E_DIR), str(i))
        patterns = out.splitlines()
        listing, _ = tool("files", str(E2E_DIR), str(i))
        if len(patterns) != len(listing.split()):
            loose.append(f"slice {i}: {len(patterns)} patterns for {len(listing.split())} files")
            continue
        for name, pattern in zip(listing.split(), patterns):
            hits = [path for path in universe if re.search(pattern, path, re.IGNORECASE)]
            if hits != [str(E2E_DIR / name)]:
                loose.append(f"{pattern} matches {len(hits)} paths, want only {name}")
    suite.check(
        not loose,
        "R6 each pattern Playwright is given matches its own spec file and nothing else",
        "R6 a pattern is loose",
        "\n".join(loose[:10]),
    )
    segment = re.search(
        r'^gate_run_segment "([^"]*)" gate_seg_ui_browser$', (SCRIPTS / "ci-local.sh").read_text(), re.M
    )
    suite.assert_eq(
        "R8 the gate segment that runs the slices is wired to every slice shard of the manifest and no other",
        " ".join(f"ui-browser-{n}" for n in range(1, EXPECTED_SLICES + 1)),
        " ".join(sorted(segment.group(1).split())) if segment else "no gate_run_segment line",
    )
    out, status = tool("files", str(E2E_DIR), str(EXPECTED_SLICES + 1))
    suite.check(status != 0, "R7 a slice the manifest does not have is refused", "R7 slice 5 of 4 was accepted", out)


def budget_cases(suite: testkit.Suite, seen: dict[str, int]) -> None:
    from bdtools.e2e import ui_slices

    table = vars(ui_slices).get(TIMINGS)
    if not isinstance(table, dict) or not table:
        suite.bad(f"R9 ui_slices.py carries the 2026-12-19 MARS timings as {TIMINGS}", "it has no such table")
        return
    ran = [s for s in table.values() if s > 0]
    fallback = sum(ran) / len(ran)
    untimed = sorted(name for name in seen if name not in table)
    predicted: list[float] = []
    for i in range(1, EXPECTED_SLICES + 1):
        out, _ = tool("files", str(E2E_DIR), str(i))
        predicted.append(sum(table.get(name, fallback) for name in out.split()) + OUTSIDE_PLAYWRIGHT_S)
    minutes = " ".join(f"{s / 60:.1f}" for s in predicted)
    suite.check(
        max(predicted) < SLICE_LIMIT_S,
        f"R9 on the 2026-12-19 MARS timings every slice is predicted under 25 minutes: {minutes} "
        f"({len(untimed)} untimed files at {fallback:.0f} s each)",
        f"R9 a slice is predicted over 25 minutes on the 2026-12-19 MARS timings: {minutes}",
        "\n".join(untimed),
    )


def check_cases(suite: testkit.Suite) -> None:
    with tempfile.TemporaryDirectory(prefix="ui-slices.") as raw:
        root = Path(raw)
        names = [f"{1100 + k}-case.spec.ts" for k in range(7)]
        e2e = make_dir(root, [*names, "helpers.ts"])
        manifest = root / "gate-shards.txt"
        manifest.write_text("static\nui-browser-1\nui-browser-2\nui-browser-3\nui-browser-selftest\n")
        mine = names[1::3]
        out, status = tool("--manifest", str(manifest), "files", str(e2e), "2")
        suite.assert_eq("C0 slice 2 of 3 is the 2nd and 5th of seven files", " ".join(mine), " ".join(out.split()))
        report = root / "report.json"

        def check(files: dict[str, list[str]], nested: bool = False) -> tuple[str, int]:
            write_json(report, spec_report(files, nested))
            return tool("--manifest", str(manifest), "check", str(report), str(e2e), "2")

        out, status = check({name: ["expected", "expected"] for name in mine})
        suite.check(
            status == 0, "C1 a report with exactly the assigned files passes", "C1 the exact set was refused", out
        )
        suite.assert_contains("C1 and says which slice it proved", "slice 2 of 3", out)
        out, status = check({name: ["skipped"] for name in mine})
        suite.check(
            status == 0,
            "C2 a file whose tests were all skipped still ran",
            "C2 an all-skipped file counts as missing",
            out,
        )
        out, status = check({name: ["expected"] for name in mine}, nested=True)
        suite.check(
            status == 0,
            "C3 specs inside a describe block count for their file",
            "C3 nested specs were not counted",
            out,
        )
        out, status = check({mine[0]: ["expected"]})
        suite.check(
            status == 1 and mine[1] in out,
            "C4 a slice that ran fewer files is refused and names the missing one",
            "C4 a missing file was accepted",
            out,
        )
        out, status = check({**{name: ["expected"] for name in mine}, names[0]: ["expected"]})
        suite.check(
            status == 1 and names[0] in out,
            "C5 a slice that ran an extra file is refused and names it",
            "C5 an extra file was accepted",
            out,
        )
        out, status = check({mine[0]: ["expected"], names[0]: ["expected"]})
        suite.check(
            status == 1 and mine[1] in out and names[0] in out,
            "C6 missing and extra are both named",
            "C6 a swapped file was accepted",
            out,
        )
        write_json(
            report,
            {
                "suites": [
                    {"title": mine[0], "file": mine[0], "specs": [{"title": "t", "file": mine[0], "tests": []}]},
                    {
                        "title": mine[1],
                        "file": mine[1],
                        "specs": [{"title": "t", "file": mine[1], "tests": [{"status": "expected"}]}],
                    },
                ]
            },
        )
        out, status = tool("--manifest", str(manifest), "check", str(report), str(e2e), "2")
        suite.check(
            status == 1 and mine[0] in out,
            "C7 a file whose specs carry no tests did not run",
            "C7 an empty spec counted as a run",
            out,
        )
        write_json(report, {"suites": []})
        out, status = tool("--manifest", str(manifest), "check", str(report), str(e2e), "2")
        suite.check(status == 1, "C8 a report with no suites is refused", "C8 an empty report was accepted", out)
        report.write_text("not json")
        out, status = tool("--manifest", str(manifest), "check", str(report), str(e2e), "2")
        suite.check(status == 1, "C9 a report that does not parse is refused", "C9 a broken report was accepted", out)
        out, status = tool("--manifest", str(manifest), "check", str(root / "missing.json"), str(e2e), "2")
        suite.check(status == 1, "C10 a missing report is refused", "C10 a missing report was accepted", out)
        out, status = tool("--manifest", str(manifest), "check", str(report), str(e2e), "4")
        suite.check(
            status != 0, "C11 a slice the manifest does not have is refused", "C11 slice 4 of 3 was accepted", out
        )
        thin = root / "thin"
        thin.mkdir()
        thin_e2e = make_dir(thin, names[:2])
        out, status = tool("--manifest", str(manifest), "files", str(thin_e2e), "3")
        suite.check(
            status == 1,
            "C12 a slice with no files assigned is refused, not run as nothing",
            "C12 an empty slice was accepted",
            out,
        )


def main() -> int:
    suite = testkit.Suite("ui-slices")
    partition_cases(suite)
    real_tree_cases(suite)
    check_cases(suite)
    return suite.finish()


if __name__ == "__main__":
    sys.exit(main())
