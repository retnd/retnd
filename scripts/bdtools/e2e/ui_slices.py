#!/usr/bin/env python3
from __future__ import annotations

import argparse
import json
import re
import sys
from collections.abc import Iterator, Sequence
from pathlib import Path
from typing import Any

MANIFEST = Path(__file__).resolve().parents[2] / "release" / "gate-shards.txt"
SLICE_SHARD = re.compile(r"ui-browser-(0|[1-9][0-9]*)")
REGEX_SPECIAL = re.compile(r"[.^$*+?()\[\]{}|\\]")
PROGRAM = "==> ui browser lane"
MARS_SPEC_SECONDS_2026_12_19: dict[str, int] = {
    "1057-validation-retired.spec.ts": 6,
    "1070-backups-footer.spec.ts": 6,
    "1106-recover-set-walkthrough.spec.ts": 11,
    "1106-recover-set.spec.ts": 46,
    "1107-select-recover.spec.ts": 31,
    "1107-walkthrough.spec.ts": 19,
    "1108-recovery-test-no-validator.spec.ts": 4,
    "1109-settings-empty-state.spec.ts": 8,
    "1111-builtin-check-settings.spec.ts": 17,
    "1111-builtin-check-walkthrough.spec.ts": 31,
    "1111-builtin-chip.spec.ts": 85,
    "1111-walkthrough.spec.ts": 70,
    "1115-dock-level-filter.spec.ts": 20,
    "1115-walkthrough.spec.ts": 19,
    "1134-verification-model.spec.ts": 92,
    "1134-walkthrough.spec.ts": 47,
    "1141-default-config-wording.spec.ts": 23,
    "1141-walkthrough.spec.ts": 38,
    "1157-1165-walkthrough.spec.ts": 33,
    "1157-gate-retention-preview.spec.ts": 5,
    "1157-gate-snapshot-detail.spec.ts": 6,
    "1157-gate-snapshot-restore.spec.ts": 4,
    "1157-gate-snapshots.spec.ts": 2,
    "1163-1164-walkthrough.spec.ts": 116,
    "1163-insecure-transport.spec.ts": 4,
    "1163-local-account-gate.spec.ts": 13,
    "1163-password-after-consent.spec.ts": 5,
    "1164-snapshot-acts-off-the-gate.spec.ts": 15,
    "1165-gate-notice.spec.ts": 7,
    "1174-dashboard-run-assurance.spec.ts": 35,
    "1175-1180-walkthrough.spec.ts": 83,
    "1175-chip-and-lifecycle.spec.ts": 32,
    "1176-1177-walkthrough.spec.ts": 44,
    "1176-recovery-test-progress.spec.ts": 36,
    "1177-shared-terminal-state.spec.ts": 8,
    "1178-validation-run-button.spec.ts": 36,
    "1179-bounded-download.spec.ts": 16,
    "1179-download-dialog.spec.ts": 37,
    "1179-folder-browser-review.spec.ts": 6,
    "1179-walkthrough.spec.ts": 42,
    "1180-backups-paging.spec.ts": 38,
    "1186-sidebar-backups-badge.spec.ts": 10,
    "1186-walkthrough.spec.ts": 22,
    "1188-settings-anchors.spec.ts": 17,
    "1189-set-workflow-hooks-edit.spec.ts": 59,
    "1190-backup-detail.spec.ts": 17,
    "1190-backups-selection-bar.spec.ts": 14,
    "1190-set-detail.spec.ts": 15,
    "1190-walkthrough.spec.ts": 24,
    "1191-backup-page.spec.ts": 9,
    "1191-backups-listing.spec.ts": 19,
    "1191-set-page.spec.ts": 13,
    "1191-step-up.spec.ts": 9,
    "1191-walkthrough.spec.ts": 19,
    "1193-source-host-on-intent.spec.ts": 64,
    "1200-operation-contrast.spec.ts": 24,
    "1200-operation-page.spec.ts": 77,
    "1200-operation-review.spec.ts": 28,
    "1200-walkthrough.spec.ts": 66,
    "1202-backups-row-menu.spec.ts": 79,
    "1202-review-fixes.spec.ts": 7,
    "1202-set-backups-link.spec.ts": 17,
    "1202-walkthrough.spec.ts": 59,
    "1203-review-fixes.spec.ts": 13,
    "1203-validators-artifact.spec.ts": 13,
    "1203-validators-settings.spec.ts": 17,
    "1203-validators-step-up.spec.ts": 29,
    "1203-validators-upload.spec.ts": 68,
    "1203-walkthrough.spec.ts": 62,
    "1216-lazy-mock-boot.spec.ts": 5,
    "1230-validator-states.spec.ts": 44,
    "1230-walkthrough.spec.ts": 39,
    "1233-validator-env.spec.ts": 56,
    "1233-walkthrough.spec.ts": 56,
    "1235-text3-contrast.spec.ts": 235,
    "1235-walkthrough.spec.ts": 29,
    "1236-flash-walkthrough.spec.ts": 3,
    "1236-theme-before-paint.spec.ts": 11,
    "1246-validators-default-root.spec.ts": 8,
    "1251-received-range-echo.spec.ts": 15,
    "1251-walkthrough.spec.ts": 16,
    "1252-destination-configure-twins.spec.ts": 37,
    "1252-s3-wizard-echo.spec.ts": 5,
    "1252-walkthrough.spec.ts": 0,
    "1253-run-button-twin.spec.ts": 1,
    "1253-twin-quoting.spec.ts": 2,
    "1253-walkthrough.spec.ts": 0,
    "1318-encryption-suites.spec.ts": 27,
    "1319-suite-equivalence.spec.ts": 8,
    "1337-settings-360-overflow.spec.ts": 3,
    "1337-walkthrough.spec.ts": 6,
    "1351-agents-audit.spec.ts": 22,
    "1351-agents-card.spec.ts": 19,
    "1351-agents-confirmations.spec.ts": 28,
    "1351-agents-contrast.spec.ts": 19,
    "1351-agents-mint.spec.ts": 39,
    "1352-agent-equivalence.spec.ts": 14,
    "1392-1393-agents-mint.spec.ts": 19,
    "1395-mint-failure.spec.ts": 20,
    "1423-agents-audit-label.spec.ts": 2,
    "1428-backups-no-layout-shift.spec.ts": 8,
    "1503-dropped-notice-flash.spec.ts": 36,
    "1504-dashboard-activity-separation.spec.ts": 15,
    "1505-show-in-terminal.spec.ts": 12,
    "1509-log-caption-header.spec.ts": 8,
    "1516-forget-unresolved-walkthrough.spec.ts": 30,
    "1516-forget-unresolved.spec.ts": 4,
    "1516-holder-key-dialog-walkthrough.spec.ts": 30,
    "1516-holder-key-header.spec.ts": 13,
    "1516-holder-key-replace-dialog.spec.ts": 5,
    "1516-holder-key-unresolved.spec.ts": 3,
    "1516-holder-key-walkthrough.spec.ts": 43,
    "1516-key-holder-chip.spec.ts": 19,
    "1516-key-holder-walkthrough.spec.ts": 54,
    "1516-keys-card.spec.ts": 18,
    "1516-orphan-supersede.spec.ts": 2,
    "1516-retire-reencrypt.spec.ts": 27,
    "1516-set-keep-previous-walkthrough.spec.ts": 27,
    "1516-set-keep-previous.spec.ts": 15,
    "1516-supersede-keep-forget.spec.ts": 39,
    "1516-walkthrough.spec.ts": 46,
    "1517-reencrypt-proposal.spec.ts": 7,
    "1517-reencrypt-walkthrough.spec.ts": 22,
    "1520-declare-validator-on-set.spec.ts": 8,
    "1525-audit-table-and-collapse.spec.ts": 9,
    "1528-retire-review.spec.ts": 29,
    "1528-retire.spec.ts": 15,
    "1541-pending-unreadable.spec.ts": 10,
    "1541-walkthrough.spec.ts": 10,
    "1592-recover-run-leave.spec.ts": 13,
    "1594-own-copy-source-gone.spec.ts": 24,
    "1604-observability-card.spec.ts": 10,
    "1611-own-copy-mismatch.spec.ts": 7,
    "1616-retire-reask-copy.spec.ts": 21,
    "1619-label-tooltip-keyboard.spec.ts": 36,
    "1619-mint-dialog-escape.spec.ts": 2,
    "1639-move-copy-aside.spec.ts": 23,
    "1646-tooltip-over-dialog.spec.ts": 15,
    "1652-backups-actions-margin.spec.ts": 40,
    "1652-walkthrough.spec.ts": 18,
    "1663-settings-labels.spec.ts": 23,
    "1699-retention-additional-form.spec.ts": 23,
    "1699-retention-slots-preview.spec.ts": 14,
    "1703-backup-defaults.spec.ts": 6,
    "1703-contrast.spec.ts": 62,
    "1703-define-domain.spec.ts": 21,
    "1703-engine-off-notice.spec.ts": 5,
    "1703-maintenance.spec.ts": 22,
    "1703-medium-contrast.spec.ts": 8,
    "1703-medium-fixed-warning.spec.ts": 4,
    "1703-medium-scenarios.spec.ts": 5,
    "1703-medium-select.spec.ts": 9,
    "1703-medium-walkthrough.spec.ts": 57,
    "1703-passphrase-canary.spec.ts": 3,
    "1703-retention-apply.spec.ts": 20,
    "1703-walkthrough.spec.ts": 142,
    "1703-wizard.spec.ts": 15,
    "1704-twin-compare.spec.ts": 6,
    "1704-twin-contrast.spec.ts": 26,
    "1704-twin-create.spec.ts": 15,
    "1704-twin-plan.spec.ts": 15,
    "1704-twin-refusal.spec.ts": 2,
    "1704-twin-walkthrough.spec.ts": 71,
    "1707-wizard-contrast.spec.ts": 8,
    "1707-wizard-declaration.spec.ts": 17,
    "1707-wizard-refusals.spec.ts": 11,
    "1707-wizard-walkthrough.spec.ts": 50,
    "1768-supersede-note.spec.ts": 6,
    "1768-walkthrough.spec.ts": 32,
    "900-log-level.spec.ts": 4,
    "901-alert-delivery.spec.ts": 8,
    "930-no-exclude-row.spec.ts": 6,
    "930-walkthrough.spec.ts": 8,
    "985-checking-and-failures.spec.ts": 7,
    "985-claims.spec.ts": 20,
    "985-copy-coverage-and-edges.spec.ts": 15,
    "985-download-outcomes.spec.ts": 25,
    "985-operator-controls-walkthrough.spec.ts": 11,
    "985-operator-controls.spec.ts": 141,
    "985-reconnect-and-log.spec.ts": 117,
    "985-recover.spec.ts": 77,
    "985-scrub-and-settings.spec.ts": 37,
    "985-visual-honesty-walkthrough.spec.ts": 15,
    "995-encryption-copies.spec.ts": 18,
    "995-encryption-fields.spec.ts": 19,
    "995-encryption-settings.spec.ts": 21,
    "996-encryption-reconnect.spec.ts": 4,
}


def slice_numbers(manifest_text: str) -> list[int]:
    numbers = []
    for line in manifest_text.splitlines():
        m = SLICE_SHARD.fullmatch(line.strip())
        if m:
            numbers.append(int(m.group(1)))
    if not numbers:
        raise ValueError("the manifest has no ui-browser-<number> shard")
    if sorted(numbers) != list(range(1, len(numbers) + 1)):
        raise ValueError(
            f"the ui-browser slices are {sorted(numbers)}, and they have to be 1 to n with no gap or repeat"
        )
    return sorted(numbers)


def partition(files: Sequence[str], index: int, count: int) -> list[str]:
    if count < 1 or not 1 <= index <= count:
        raise ValueError(f"slice {index} of {count} does not exist")
    timed = MARS_SPEC_SECONDS_2026_12_19
    ran = [seconds for seconds in timed.values() if seconds > 0]
    untimed = sum(ran) / len(ran) if ran else 1.0

    def cost(name: str) -> float:
        return timed.get(name, untimed)

    loads = [0.0] * count
    slices: list[list[str]] = [[] for _ in range(count)]
    for name in sorted(files, key=lambda name: (-cost(name), name)):
        lightest = min(range(count), key=lambda k: (loads[k], k))
        loads[lightest] += cost(name)
        slices[lightest].append(name)
    return sorted(slices[index - 1])


def spec_files(e2e_dir: Path) -> list[str]:
    return sorted(
        p.relative_to(e2e_dir).as_posix() for p in e2e_dir.rglob("*.spec.ts") if "node_modules" not in p.parts
    )


def assigned(e2e_dir: Path, index: int, manifest: Path) -> tuple[list[str], int]:
    count = len(slice_numbers(manifest.read_text()))
    return partition(spec_files(e2e_dir), index, count), count


def pattern(relative: str) -> str:
    return "/" + REGEX_SPECIAL.sub(lambda m: "\\" + m.group(0), relative) + "$"


def ran_files(node: dict[str, Any], inherited: str = "") -> Iterator[str]:
    here = node.get("file") or inherited
    for spec in node.get("specs") or []:
        if spec.get("tests"):
            yield str(spec.get("file") or here)
    for child in node.get("suites") or []:
        yield from ran_files(child, here)


def check(report_path: Path, e2e_dir: Path, index: int, manifest: Path) -> int:
    try:
        report = json.loads(report_path.read_text())
        ran = {Path(name).as_posix() for suite in report.get("suites") or [] for name in ran_files(suite)}
    except (OSError, ValueError, AttributeError, TypeError) as err:
        print(f"{PROGRAM}: the slice check cannot read {report_path}: {err}", file=sys.stderr)
        return 1
    want, count = assigned(e2e_dir, index, manifest)
    missing = sorted(set(want) - ran)
    extra = sorted(ran - set(want))
    for name in missing:
        print(f"{PROGRAM}: slice {index} of {count} did not run {name}, which it was assigned", file=sys.stderr)
    for name in extra:
        print(f"{PROGRAM}: slice {index} of {count} ran {name}, which is not in its assignment", file=sys.stderr)
    if missing or extra or not want:
        return 1
    print(f"{PROGRAM}: slice {index} of {count} ran exactly its {len(want)} assigned files")
    return 0


def main(argv: list[str]) -> int:
    parser = argparse.ArgumentParser(prog="ui_slices.py")
    parser.add_argument("--manifest", type=Path, default=MANIFEST)
    sub = parser.add_subparsers(dest="command", required=True)
    sub.add_parser("numbers")
    for name in ("files", "patterns"):
        p = sub.add_parser(name)
        p.add_argument("e2e_dir", type=Path)
        p.add_argument("index", type=int)
    c = sub.add_parser("check")
    c.add_argument("report", type=Path)
    c.add_argument("e2e_dir", type=Path)
    c.add_argument("index", type=int)
    args = parser.parse_args(argv)
    try:
        if args.command == "numbers":
            print("\n".join(map(str, slice_numbers(args.manifest.read_text()))))
            return 0
        if args.command == "check":
            return check(args.report, args.e2e_dir, args.index, args.manifest)
        files, count = assigned(args.e2e_dir, args.index, args.manifest)
    except (OSError, ValueError) as err:
        print(f"{PROGRAM}: {err}", file=sys.stderr)
        return 2
    if not files:
        print(f"{PROGRAM}: slice {args.index} of {count} has no spec files under {args.e2e_dir}", file=sys.stderr)
        return 1
    print("\n".join(files if args.command == "files" else map(pattern, files)))
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
