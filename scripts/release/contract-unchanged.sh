#!/usr/bin/env bash
# Shared by check-epic-{n,t,u}-closed.sh (#1407): names the files of the
# canonical container contract that moved since a base commit, one per line,
# and prints nothing when none did. Run from inside the repository to check:
#
#     bash scripts/release/contract-unchanged.sh <base>
#
# A release cut moves the image tag in every one of these files and
# canonical.json's release record (image.tag, image.reference,
# image.published, image.note), and none of that changes how a container is
# run (#1331). So a file counts as moved when it is new, gone, or differs from
# its base once those are set aside: every ghcr.io/retnd/retnd:X.Y.Z (or
# retnd/retnd:X.Y.Z) reference reads as one placeholder, and canonical.json's
# four release fields are dropped before the two sides are compared. Anything
# else, a port, a path, a registry, a tag that is not a release version, a
# field outside the release record, is still a move and is named. The arm64
# claim is set aside too (#1493): a release stopped targeting linux/arm64
# (#1452), which is a release target decision and not a change in how a
# container is run. Compose files lose their `- arm64` lines and JSON files
# lose "arm64" from every list; any other architecture still counts. A
# comment-only line in a compose file is not how a container runs either. The
# engine's documented memory (memory_recommended 512Mi or 1Gi after memory_idle
# 128Mi, and the three memory_sizing lines of 0.9.0, #1707) and the one sentence
# about deleting the source (TrueNAS description, Unraid overview) are set aside
# by their exact text; nothing reads them as a limit. An untracked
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
engine_memory = re.compile(r"^([ \t]*memory_idle: 128Mi\r?\n)[ \t]*memory_recommended: (?:512Mi|1Gi)\r?\n", re.MULTILINE)
sizing_lines = re.compile(
    r"^[ \t]*(?:memory_sizing: 250 MiB plus 0\.7 KiB each; 1Gi about 500,000, 2Gi for 1m"
    r"|memory_sizing_cpus: sizes are for 4 CPUs; add up to 24Mi per CPU above 4, or use a cpuset"
    r"|memory_sizing_512Mi: about 200,000 entries; 100,000 if most are directories wants 1Gi)\r?$\n?",
    re.MULTILINE,
)
source_delete_sentence = re.compile(
    r" After a verified backup it deletes\s+the\s+source file, in every set that is not read-only"
    r" \(an incremental set never\s+deletes from its source\)\."
)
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
        text = source_delete_sentence.sub("", sizing_lines.sub("", engine_memory.sub(r"\1", text)))
    return release.sub(r"\1:<release>", text)
name = sys.argv[1]
with open(name, encoding="utf-8", errors="surrogateescape") as fh:
    now = fh.read()
sys.exit(0 if norm(sys.stdin.read(), name) == norm(now, name) else 1)
' "$f"; then
    echo "$f"
  fi
done
exit 0
