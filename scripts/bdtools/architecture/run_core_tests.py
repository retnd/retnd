from __future__ import annotations

import os
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from bdtools import architecture as arch
from bdtools import harness
from bdtools.architecture import core_readers

PROGRAM = "run-core-tests"
GO_TEST = ["go", "test", "-race", "-timeout", "45m"]


def tree_is_dirty(root: Path) -> bool:
    return bool(harness.sh_out(["git", "-C", str(root), "status", "--porcelain"], check=False).strip())


def module_path(core: Path) -> str:
    env = {**os.environ, "GOWORK": "off"}
    return str(harness.sh(["go", "list", "-m"], cwd=core, env=env).stdout.strip())


def split_packages(
    module: str, packages: list[str], readers: dict[str, str], shard: str
) -> tuple[list[str], list[str]]:
    real: list[str] = []
    deletion: list[str] = []
    for package in packages:
        kopia = "/internal/backupengine/kopia" in package
        if (shard == "core-kopia" and not kopia) or (shard == "core-rest" and kopia):
            continue
        relative = package.removeprefix(module).lstrip("/")
        argument = f"./{relative}" if relative else "."
        deletion.append(argument)
        if relative in readers:
            real.append(argument)
    return real, deletion


def run(root: Path, shard: str, packages: list[str]) -> int:
    readers, problems = core_readers.read_readers(root)
    if problems:
        harness.die(problems[0], *problems[1:])
    core = root / "core"
    real, deletion = split_packages(module_path(core), packages, readers, shard)
    env = {**os.environ, "GOWORK": "off"}

    if real:
        print(f"==> go test -race ({len(real)} packages that read the provider tree, in the real tree)")
        harness.sh([*GO_TEST, *real], cwd=core, capture=False, env=env)

    if tree_is_dirty(root):
        harness.note("the working tree has uncommitted changes, so a worktree of HEAD would test the last commit")
        remaining = [package for package in deletion if package not in real]
        if remaining:
            print(f"==> go test -race ({len(remaining)} packages, in the working tree)")
            harness.sh([*GO_TEST, *remaining], cwd=core, capture=False, env=env)
        harness.note("core's tests passed in the working tree, and were not run without apps/")
        return harness.EXIT_CANNOT_RUN

    if deletion:
        with arch.worktree(root) as tree:
            harness.sh(["rm", "-rf", str(tree / "apps")])
            print(f"==> go test -race ({len(deletion)} packages, in a tree with apps/ deleted)")
            harness.sh(
                [*GO_TEST, *deletion],
                cwd=tree / "core",
                capture=False,
                env={**env, "RETND_CORE_WITHOUT_APPS": "1"},
            )
    return harness.EXIT_OK


def main(argv: list[str]) -> int:
    harness.set_program(PROGRAM)
    harness.install_signal_handlers()
    shard = argv[1] if len(argv) > 1 and argv[0] == "--shard" else ""
    packages = argv[argv.index("--") + 1 :] if "--" in argv else []
    if not packages:
        print("usage: run-core-tests.sh --shard <name or empty> -- <core package import path>...", file=sys.stderr)
        return harness.EXIT_USAGE
    root = arch.resolve_toplevel()
    return harness.finish(lambda: run(root, shard, packages))


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
