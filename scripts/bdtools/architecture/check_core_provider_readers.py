from __future__ import annotations

import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from bdtools import architecture as arch
from bdtools import harness
from bdtools.architecture import core_readers

PROGRAM = "check-core-provider-readers"


def problems(root: Path) -> list[str]:
    entries, found = core_readers.read_readers(root)
    scanned = core_readers.scan(root / "core")
    listed = core_readers.READERS_FILE
    for directory in entries:
        if not (root / "core" / directory).is_dir():
            found.append(f"{listed} names {directory}, which is not a directory in core")
        elif directory not in scanned:
            found.append(
                f"{listed} lists core/{directory}, but no file in it names the provider tree, uses the marker or "
                "walks from a root outside core any more, so it no longer reads it: take it off the list"
            )
    for directory, hits in scanned.items():
        if directory not in entries:
            file, line, what = hits[0]
            found.append(
                f"{file}:{line} {what} and core/{directory} is not in {listed}. "
                "Core's tests run in a tree without apps/, and the packages on that list run in the real tree as well, "
                "so a test that reads apps/ outside it never runs where it can see it. Stop it reading the "
                "provider tree, or add the package to the list with what it reads."
            )
    return found


def body(root: Path) -> int:
    found = problems(root)
    for problem in found:
        print(f"FAIL: {problem}", file=sys.stderr)
    if found:
        return harness.EXIT_FAILED
    entries, _ = core_readers.read_readers(root)
    print(f"OK: the {len(entries)} core packages that read the provider tree are exactly the ones listed.")
    return harness.EXIT_OK


def main() -> int:
    harness.set_program(PROGRAM)
    harness.install_signal_handlers()
    root = arch.resolve_toplevel()
    return harness.finish(lambda: body(root))


if __name__ == "__main__":
    sys.exit(main())
