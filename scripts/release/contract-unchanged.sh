#!/usr/bin/env bash
# Shared by check-epic-{n,t,u}-closed.sh (#1407): names the files of the
# canonical container contract that moved since a base commit, one per line,
# and prints nothing when none did. Run from inside the repository to check:
#
#     bash scripts/release/contract-unchanged.sh <base>
#
# A release cut moves the image tag in every one of these files and
# canonical.json's release record (image.tag, image.reference, image.published,
# image.note), and none of that changes how a container is run (#1331). So a file
# counts as moved when it is new, gone, or differs once these are set aside:
# release references (ghcr.io/retnd/retnd:X.Y.Z or retnd/retnd:X.Y.Z), those four
# fields and retainedBinaries (#1714); the arm64 claim (#1493, #1452), as
# `- arm64` lines and "arm64" in JSON lists; comment-only lines; a
# RETND_INCREMENTAL_ENGINE line that is empty or the plain passthrough (#1702);
# the engine's sizing lines under x-canonical-runtime in container/compose.yaml,
# values included (#1706); and the source deletion sentence, once, in the TrueNAS
# app.yaml description and the Unraid retnd.xml overview (#1707). The last two
# count only as that exact edit to a base without them. Anything else, a port, a
# path, a registry, a tag that is not a release version, another architecture, a
# field outside the release record, is still a move and is named. An untracked
# file in one of those places counts as a change.
set -uo pipefail

base="${1:?usage: contract-unchanged.sh <base commit>}"

paths=(
  container/compose.yaml
  ':(glob)apps/*/compose/**'
  apps/unraid/template
  apps/truenas/catalog
  distribution/packaging/canonical.json
  distribution/packaging/compliance.json
  distribution/packaging/conformance.json
  distribution/packaging/submission.json
  apps/common/platform/capabilities
)
changed="$(git diff --name-only "$base" -- "${paths[@]}"; git ls-files --others --exclude-standard -- "${paths[@]}")"
for f in $changed; do
  if ! git cat-file -e "$base:$f" 2>/dev/null || [ ! -e "$f" ]; then
    echo "$f"
    continue
  fi
  if ! git show "$base:$f" | python3 -c '
import json, re, sys
release = re.compile(r"((?:ghcr\.io/)?retnd/retnd):[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.]+)?(?![0-9A-Za-z.-])")
comment_line = re.compile(r"^[ \t]*#.*$\n?", re.MULTILINE)
arm64_line = re.compile(r"^[ \t]*-[ \t]*arm64[ \t]*\r?$\n?", re.MULTILINE)
incremental_engine_line = re.compile(r"^[ \t]*RETND_INCREMENTAL_ENGINE[ \t]*[:=][ \t]*(?:\"?\$\{RETND_INCREMENTAL_ENGINE:-\}\"?|\"\")?[ \t]*\r?$\n?", re.MULTILINE)
top_level_line = re.compile(r"^\S.*$", re.MULTILINE)
declared_edits = {
    "container/compose.yaml": (
        "x-canonical-runtime:",
        """    engine:
      memory_idle: 128Mi
      memory_recommended: 512Mi
""",
        """    engine:
      memory_idle: 128Mi
      memory_recommended: 1Gi
      memory_sizing: 250 MiB plus 0.7 KiB each; 1Gi about 500,000, 2Gi for 1m
      memory_sizing_cpus: sizes are for 4 CPUs; add up to 24Mi per CPU above 4, or use a cpuset
      memory_sizing_512Mi: about 200,000 entries; 100,000 if most are directories wants 1Gi
""",
    ),
    "apps/truenas/catalog/app.yaml": (
        "description: >-",
        """  catalog of everything it holds.
""",
        """  catalog of everything it holds. After a verified backup it deletes the
  source file, in every set that is not read-only (an incremental set never
  deletes from its source).
""",
    ),
    "apps/unraid/template/retnd.xml": (
        "<Container version=\"2\">",
        """keeps a durable catalog of everything it holds.
""",
        """keeps a durable catalog of everything it holds. After a verified backup it deletes the source file, in every set that is not read-only (an incremental set never deletes from its source).
""",
    ),
}
def undo_declared_edit(name, before, after):
    if name not in declared_edits:
        return after
    section, old, new = declared_edits[name]
    if before.count(old) != 1 or new in before or after.count(new) != 1:
        return after
    if top_level_line.findall(after[:after.index(new)])[-1:] != [section]:
        return after
    return after.replace(new, old)
def drop_arm64(node):
    if isinstance(node, dict):
        return {k: drop_arm64(v) for k, v in node.items()}
    if isinstance(node, list):
        return [drop_arm64(v) for v in node if v != "arm64"]
    return node
def norm(text, name):
    if name.endswith(".json"):
        try:
            doc = json.loads(text)
        except ValueError:
            return text
        if name.endswith("distribution/packaging/canonical.json"):
            image = doc.get("image")
            if isinstance(image, dict):
                for k in ("tag", "reference", "published", "note"):
                    image.pop(k, None)
            for k in ("retainedBinaries", "_retainedBinaries_comment"):
                doc.pop(k, None)
        text = json.dumps(drop_arm64(doc), sort_keys=True, indent=1)
    else:
        text = incremental_engine_line.sub("", comment_line.sub("", arm64_line.sub("", text)))
    return release.sub(r"\1:<release>", text)
name = sys.argv[1]
with open(name, encoding="utf-8", errors="surrogateescape") as fh:
    now = norm(fh.read(), name)
base = norm(sys.stdin.read(), name)
sys.exit(0 if base == undo_declared_edit(name, base, now) else 1)
' "$f"; then
    echo "$f"
  fi
done
exit 0
