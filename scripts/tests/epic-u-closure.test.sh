#!/usr/bin/env bash
# The EPIC U closing check can fail (#1353): a mutation self-test with a
# negative control for each guard in scripts/release/check-epic-u-closed.sh.
#
# Same shape as scripts/tests/epic-t-closure.test.sh, on purpose: every case
# plants one violation in a throwaway repository, runs the real script against
# it and asserts the distinct message, not only the exit status. The controls
# are the clean repository and a change beside the guarded places. There is one
# case per refusal the issue names (a moved compose file, a second migration, a
# BLOCKED row) and one clean case, so removing any refusal turns its case red.
#
# The Go half (the matrix in closing mode) is not run here (EPIC_U_SKIP_GO=1);
# core/tests/agentgate has its own lie table for it.
#
# Run directly (`bash scripts/tests/epic-u-closure.test.sh`) or let the gate run
# it: scripts/ci-local.sh invokes it. No Docker, no network, a few seconds.
set -uo pipefail

REPO_ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
CHECK="$REPO_ROOT/scripts/release/check-epic-u-closed.sh"

echo "==> EPIC U closing check: each guard fires on its violation and stays quiet on the control"

checks=0
failures=0
pass() { checks=$((checks + 1)); printf '    ok   %s\n' "$1"; }
fail() {
  checks=$((checks + 1)); failures=$((failures + 1))
  printf '    FAIL %s\n' "$1" >&2
  [ $# -gt 1 ] && printf '%s\n' "$2" | sed 's/^/         | /' >&2
}

[ -f "$CHECK" ] || { fail "scripts/release/check-epic-u-closed.sh exists"; echo "epic-u-closure: $checks checks, $failures failures"; exit 1; }

SANDBOX="$(mktemp -d "${TMPDIR:-/tmp}/epic-u-closure.XXXXXX")"
case "$SANDBOX" in
  /*/epic-u-closure.*) ;;
  *) echo "refusing to use sandbox path [$SANDBOX]" >&2; exit 1 ;;
esac
trap 'rm -rf "$SANDBOX"' EXIT
. "$REPO_ROOT/scripts/tests/lib/closure-to-file.sh"

matrix_table() { # $1 = status cell of the one exit-gate row
  printf '%s\n' \
    '| ID | Claim | Executable proof | Falsification | Status | Waits on |' \
    '|---|---|---|---|---|---|' \
    "| U1.1 | a claim | \`pkg:TestReal\` | a mutation, run 2026-11-11 | $1 | - |" \
    '| UV.1 | a guard | `pkg:TestReal` | a mutation | PASS | - |'
}

# A repository with every guarded place present and the migrations up to 0021
# in it, committed as the base. $1 names it. Prints its path.
make_repo() {
  local dir="$SANDBOX/$1"
  mkdir -p "$dir" && cd "$dir" || return 1
  git init -q . && git config user.name t && git config user.email t@example.invalid
  mkdir -p container apps/a/compose apps/b/compose apps/unraid/template apps/truenas/catalog \
    distribution/packaging apps/common/platform/capabilities core/migrations apps/a/docs docs/conformance
  echo "services: {}" > container/compose.yaml
  echo "a: 1" > apps/a/compose/compose.yaml
  echo "b: 1" > apps/b/compose/compose.yaml
  echo "<x/>" > apps/unraid/template/retnd.xml
  echo "name: x" > apps/truenas/catalog/app.yaml
  for f in canonical compliance conformance submission; do echo "{}" > "distribution/packaging/$f.json"; done
  echo "package capabilities" > apps/common/platform/capabilities/capabilities.go
  echo "-- 15" > core/migrations/0015_retained_copy_encryption.sql
  echo "-- 21" > core/migrations/0021_encryption_default_suite.sql
  echo "readme" > apps/a/docs/README.md
  git add -A && git commit -q -m base
  git rev-parse HEAD > "$SANDBOX/$1.base"
  matrix_table "PASS" > docs/conformance/epic-u-matrix.md
  mkdir -p docs/site/tools docs/site/screens
  echo '{"gifs":[{"name":"agents-mint"},{"name":"agents-audit"}]}' > docs/site/tools/agents-captures.json
  : > docs/site/screens/agents-mint.gif; : > docs/site/screens/agents-audit.gif
  cd "$SANDBOX" || return 1
  printf '%s' "$dir"
}

run_check() { (cd "$1" && EPIC_U_ROOT="$1" EPIC_U_BASE="${BASE_OVERRIDE:-$(cat "$SANDBOX/$(basename "$1").base")}" EPIC_U_TIP="${TIP_SHA:-WORKTREE}" EPIC_U_SKIP_GO=1 bash "$CHECK" 2>&1); }
add_0022() { echo "-- 22" > "$1/core/migrations/0022_agent_access.sql"; (cd "$1" && git add -A && git commit -q -m "epic"); }

expect_pass() { # name repo
  local out rc
  out="$(run_check "$2")"; rc=$?
  if [ "$rc" -eq 0 ] && grep -q 'epic-u-closed: ok$' <<<"$out"; then pass "$1"; else fail "$1" "$out"; fi
}
expect_fail() { # name repo message
  local out rc
  out="$(run_check "$2")"; rc=$?
  if [ "$rc" -ne 0 ] && grep -qF "$3" <<<"$out"; then pass "$1"; else fail "$1" "exit $rc, wanted: $3
$out"; fi
}

# Control: the epic's one migration, a matrix with no BLOCKED row, nothing else.
r="$(make_repo control)"; add_0022 "$r"
expect_pass "control: the new migration 0022 and a matrix with no BLOCKED row pass" "$r"

# Control: a change outside every guarded place.
r="$(make_repo outside)"; add_0022 "$r"
echo "more" >> "$r/apps/a/docs/README.md"; (cd "$r" && git commit -qam "docs")
expect_pass "control: a change beside the guarded places does not fire the guard" "$r"

# Guard 1, the canonical deployment is an empty diff. One violation per group.
msg='the canonical container contract moved'
r="$(make_repo g1-compose)"; add_0022 "$r"; echo "ports: ['9999:9999']" >> "$r/container/compose.yaml"; (cd "$r" && git commit -qam x)
expect_fail "the canonical deployment: an edit to container/compose.yaml is refused" "$r" "$msg"
r="$(make_repo g1-app-compose)"; add_0022 "$r"; echo "c: 1" >> "$r/apps/b/compose/compose.yaml"; (cd "$r" && git commit -qam x)
expect_fail "the canonical deployment: an edit to a file under apps/*/compose is refused" "$r" "apps/b/compose/compose.yaml"
r="$(make_repo g1-new-compose)"; add_0022 "$r"; echo "n: 1" > "$r/apps/a/compose/extra.yaml"
expect_fail "the canonical deployment: a new, untracked file under apps/*/compose is refused" "$r" "apps/a/compose/extra.yaml"
r="$(make_repo g1-unraid)"; add_0022 "$r"; echo "<y/>" >> "$r/apps/unraid/template/retnd.xml"; (cd "$r" && git commit -qam x)
expect_fail "the canonical deployment: an edit to the Unraid template is refused" "$r" "apps/unraid/template/retnd.xml"
r="$(make_repo g1-truenas)"; add_0022 "$r"; echo "v: 2" >> "$r/apps/truenas/catalog/app.yaml"; (cd "$r" && git commit -qam x)
expect_fail "the canonical deployment: an edit to the TrueNAS catalog is refused" "$r" "apps/truenas/catalog/app.yaml"
for f in canonical compliance conformance submission; do
  r="$(make_repo "g1-$f")"; add_0022 "$r"; echo '{"x":1}' > "$r/distribution/packaging/$f.json"; (cd "$r" && git commit -qam x)
  expect_fail "the canonical deployment: an edit to packaging/$f.json is refused" "$r" "distribution/packaging/$f.json"
done
r="$(make_repo g1-caps)"; add_0022 "$r"; echo "// x" >> "$r/apps/common/platform/capabilities/capabilities.go"; (cd "$r" && git commit -qam x)
expect_fail "the capability contract: an edit under apps/common/platform/capabilities is refused" "$r" "apps/common/platform/capabilities/capabilities.go"

# Guard 1 and a release cut (#1407). Cutting a release moves the image tag in
# every guarded file and canonical.json's release record, and none of that
# changes how a container is run, so a cut alone passes and a real change hidden
# inside a cut is still refused (the same rule the N and T checks hold).
seed_release() { # repo version published -> the guarded files carry that release
  local v="$2" pub="$3"
  printf 'services:\n  retnd:\n    image: ${IMAGE:-ghcr.io/retnd/retnd:%s}\n    ports: ["8080:8080"]\n' "$v" > "$1/container/compose.yaml"
  printf 'services:\n  retnd:\n    image: ghcr.io/retnd/retnd:%s\n' "$v" > "$1/apps/a/compose/compose.yaml"
  printf 'IMAGE=ghcr.io/retnd/retnd:%s\n' "$v" > "$1/apps/b/compose/.env"
  printf '<x>\n  <Repository>ghcr.io/retnd/retnd:%s</Repository>\n</x>\n' "$v" > "$1/apps/unraid/template/retnd.xml"
  printf '{\n  "image": {\n    "registry": "ghcr.io",\n    "repository": "retnd/retnd",\n    "tag": "%s",\n    "reference": "ghcr.io/retnd/retnd:%s",\n    "published": %s,\n    "note": ["%s is the release this names, published=%s"]\n  },\n  "listenPort": 8080\n}\n' "$v" "$v" "$pub" "$v" "$pub" > "$1/distribution/packaging/canonical.json"
}
make_cut_repo() { # name -> a repository whose base carries 0.7.2, with the epic's migration, cut to 0.8.0
  local r
  r="$(make_repo "$1")"
  seed_release "$r" 0.7.2 true
  (cd "$r" && git add -A && git commit -q -m "0.7.2" && git rev-parse HEAD > "$SANDBOX/$1.base")
  add_0022 "$r"
  seed_release "$r" 0.8.0 false
  printf '%s' "$r"
}
r="$(make_cut_repo cut-control)"; (cd "$r" && git commit -qam "cut 0.8.0")
expect_pass "control: a release version bump alone is not a move" "$r"
r="$(make_cut_repo cut-uncommitted)"
expect_pass "control: the same cut, not yet committed, passes" "$r"
r="$(make_cut_repo cut-port)"; sed -i.bak 's/8080:8080/9999:8080/' "$r/container/compose.yaml" && rm -f "$r/container/compose.yaml.bak"; (cd "$r" && git commit -qam x)
expect_fail "a release cut that also moves a port in container/compose.yaml is refused, and the file named" "$r" "container/compose.yaml"
r="$(make_cut_repo cut-latest)"; printf 'services:\n  retnd:\n    image: ghcr.io/retnd/retnd:latest\n' > "$r/apps/a/compose/compose.yaml"; (cd "$r" && git commit -qam x)
expect_fail "an image tag moved off a release version to latest is refused" "$r" "apps/a/compose/compose.yaml"
r="$(make_cut_repo cut-field)"; sed -i.bak 's/"listenPort": 8080/"listenPort": 8081/' "$r/distribution/packaging/canonical.json" && rm -f "$r/distribution/packaging/canonical.json.bak"; (cd "$r" && git commit -qam x)
expect_fail "canonical.json: a cut that also changes a field outside the release record is refused" "$r" "distribution/packaging/canonical.json"
make_retained_repo() { # name -> a base whose canonical.json still carries retainedBinaries and its comment (#1714), removed in the working tree
  local r
  r="$(make_repo "$1")"
  printf '{\n  "_retainedBinaries_comment": ["kept for one release"],\n  "listenPort": 8080,\n  "retainedBinaries": {"/old": "/new"}\n}\n' > "$r/distribution/packaging/canonical.json"
  (cd "$r" && git add distribution/packaging/canonical.json && git commit -q -m "retained" && git rev-parse HEAD > "$SANDBOX/$1.base")
  printf '%s' "$r"
}
r="$(make_retained_repo retained-removed)"; add_0022 "$r"; printf '{\n  "listenPort": 8080\n}\n' > "$r/distribution/packaging/canonical.json"; (cd "$r" && git commit -qam x)
expect_pass "canonical.json: dropping retainedBinaries and its comment (#1714) is not a move" "$r"
r="$(make_retained_repo retained-other)"; add_0022 "$r"; printf '{\n  "retainedBinaries": {"/old": "/new"}\n}\n' > "$r/distribution/packaging/canonical.json"; (cd "$r" && git commit -qam x)
expect_fail "canonical.json: dropping retainedBinaries together with another key is still refused, and the file named" "$r" "distribution/packaging/canonical.json"
r="$(make_retained_repo retained-changed)"; add_0022 "$r"; printf '{\n  "_retainedBinaries_comment": ["kept for one release"],\n  "listenPort": 9090,\n  "retainedBinaries": {"/old": "/new"}\n}\n' > "$r/distribution/packaging/canonical.json"; (cd "$r" && git commit -qam x)
expect_fail "canonical.json: changing a key other than the retained pair is still refused, and the file named" "$r" "distribution/packaging/canonical.json"
r="$(make_cut_repo cut-removed)"; (cd "$r" && git rm -qf apps/unraid/template/retnd.xml && git commit -qam x)
expect_fail "a cut that removes a guarded file is refused" "$r" "apps/unraid/template/retnd.xml"

# Guard 1 and the arm64 claim (#1493). Dropping linux/arm64 from what a release
# claims (#1452) is a release target decision, not the epic moving how a
# container runs, so a cut that also drops the claim passes. Adding any other
# architecture is still a move.
make_arch_cut_repo() { # name -> a base that claims amd64 and arm64, cut to 0.8.0 claiming amd64 only
  local r
  r="$(make_repo "$1")"
  seed_release "$r" 0.7.2 true
  printf 'x-architectures:\n  - amd64\n  - arm64\n' >> "$r/apps/a/compose/compose.yaml"
  echo '{"claim": {"architectures": ["amd64", "arm64"]}}' > "$r/distribution/packaging/conformance.json"
  (cd "$r" && git add -A && git commit -q -m "0.7.2" && git rev-parse HEAD > "$SANDBOX/$1.base")
  add_0022 "$r"
  seed_release "$r" 0.8.0 false
  printf 'x-architectures:\n  - amd64\n' >> "$r/apps/a/compose/compose.yaml"
  echo '{"claim": {"architectures": ["amd64"]}}' > "$r/distribution/packaging/conformance.json"
  printf '%s' "$r"
}
r="$(make_arch_cut_repo arch-drop)"; (cd "$r" && git commit -qam "cut 0.8.0, amd64 only")
expect_pass "control: a cut that also drops the arm64 claim is not a move" "$r"
r="$(make_arch_cut_repo arch-comment)"; printf '# a comment about platforms\n' >> "$r/container/compose.yaml"; (cd "$r" && git commit -qam "cut 0.8.0, a comment")
expect_pass "control: a comment-only line added to a compose file is not a move" "$r"
r="$(make_arch_cut_repo arch-add-yaml)"; printf '  - riscv64\n' >> "$r/apps/a/compose/compose.yaml"; (cd "$r" && git commit -qam x)
expect_fail "a cut that adds another architecture to a compose file is refused" "$r" "apps/a/compose/compose.yaml"
r="$(make_arch_cut_repo arch-add-json)"; echo '{"claim": {"architectures": ["amd64", "riscv64"]}}' > "$r/distribution/packaging/conformance.json"; (cd "$r" && git commit -qam x)
expect_fail "a cut that adds another architecture to conformance.json is refused" "$r" "distribution/packaging/conformance.json"

r="$(make_cut_repo declared-compose)"; printf '      RETND_INCREMENTAL_ENGINE: ${RETND_INCREMENTAL_ENGINE:-}\n' >> "$r/container/compose.yaml"; (cd "$r" && git commit -qam "cut 0.8.0, the declared passthrough")
expect_pass "control: the declared RETND_INCREMENTAL_ENGINE passthrough in container/compose.yaml is not a move (#1702)" "$r"
r="$(make_cut_repo declared-adapters)"
printf '      RETND_INCREMENTAL_ENGINE: ""\n' >> "$r/apps/a/compose/compose.yaml"
printf '      RETND_INCREMENTAL_ENGINE: "${RETND_INCREMENTAL_ENGINE:-}"\n' >> "$r/apps/b/compose/compose.yaml"
printf 'RETND_INCREMENTAL_ENGINE=\n' >> "$r/apps/b/compose/.env"
(cd "$r" && git add -A && git commit -qm "cut 0.8.0, the declared passthrough in the adapters")
expect_pass "control: the declared passthrough in the adapter compose files and env file is not a move (#1702)" "$r"
r="$(make_cut_repo declared-value)"; printf '      RETND_INCREMENTAL_ENGINE: "1"\n' >> "$r/container/compose.yaml"; (cd "$r" && git commit -qam x)
expect_fail "a RETND_INCREMENTAL_ENGINE line with a value other than the declared passthrough is refused" "$r" "container/compose.yaml"
r="$(make_cut_repo declared-other-key)"; printf '      RETND_OTHER_SWITCH: ${RETND_OTHER_SWITCH:-}\n' >> "$r/container/compose.yaml"; (cd "$r" && git commit -qam x)
expect_fail "a passthrough of any other variable is still refused" "$r" "container/compose.yaml"
r="$(make_cut_repo declared-and-port)"; printf '      RETND_INCREMENTAL_ENGINE: ${RETND_INCREMENTAL_ENGINE:-}\n' >> "$r/container/compose.yaml"; sed -i.bak 's/8080:8080/9999:8080/' "$r/container/compose.yaml" && rm -f "$r/container/compose.yaml.bak"; (cd "$r" && git commit -qam x)
expect_fail "the declared passthrough beside a moved port is still refused" "$r" "container/compose.yaml"
r="$(make_cut_repo declared-env-value)"; printf 'RETND_INCREMENTAL_ENGINE=1\n' >> "$r/apps/b/compose/.env"; (cd "$r" && git commit -qam x)
expect_fail "an env file that sets RETND_INCREMENTAL_ENGINE to a value is refused" "$r" "apps/b/compose/.env"

# Guard 1 and the documentation the 0.9.0 cut changed on purpose (#1707): the
# engine's recommended memory and its three sizing lines in the x-canonical-runtime
# block of container/compose.yaml, and the one sentence about deleting the source
# in the TrueNAS description and the Unraid overview. Those exact lines are not a
# move. Any other value, key or setting beside them still is.
make_docs_repo() {
  local r
  r="$(make_repo "$1")"
  seed_release "$r" 0.7.2 true
  printf 'x-canonical-runtime:\n  resources:\n    engine:\n      memory_idle: 128Mi\n      memory_recommended: 512Mi\n      cpu_recommended: "1"\n    web-ui:\n      memory_idle: 32Mi\n      memory_recommended: 128Mi\n' >> "$r/container/compose.yaml"
  printf 'description: >-\n  Pulls backup artifacts, verifies\n  them, and keeps a durable\n  catalog of everything it holds.\n\nhome: x\n' > "$r/apps/truenas/catalog/app.yaml"
  printf '<x>\n  <Repository>ghcr.io/retnd/retnd:0.7.2</Repository>\n  <Overview>\n    retnd keeps a durable catalog of everything it holds.\n  </Overview>\n</x>\n' > "$r/apps/unraid/template/retnd.xml"
  (cd "$r" && git add -A && git commit -q -m "0.7.2" && git rev-parse HEAD > "$SANDBOX/$1.base")
  add_0022 "$r"
  seed_release "$r" 0.8.0 false
  printf 'x-canonical-runtime:\n  resources:\n    engine:\n      memory_idle: 128Mi\n      memory_recommended: 1Gi\n      memory_sizing: 250 MiB plus 0.7 KiB each; 1Gi about 500,000, 2Gi for 1m\n      memory_sizing_cpus: sizes are for 4 CPUs; add up to 24Mi per CPU above 4, or use a cpuset\n      memory_sizing_512Mi: about 200,000 entries; 100,000 if most are directories wants 1Gi\n      cpu_recommended: "1"\n    web-ui:\n      memory_idle: 32Mi\n      memory_recommended: 128Mi\n' >> "$r/container/compose.yaml"
  printf 'description: >-\n  Pulls backup artifacts, verifies\n  them, and keeps a durable\n  catalog of everything it holds. After a verified backup it deletes the\n  source file, in every set that is not read-only (an incremental set never\n  deletes from its source).\n\nhome: x\n' > "$r/apps/truenas/catalog/app.yaml"
  printf '<x>\n  <Repository>ghcr.io/retnd/retnd:0.8.0</Repository>\n  <Overview>\n    retnd keeps a durable catalog of everything it holds. After a verified backup it deletes the source file, in every set that is not read-only (an incremental set never deletes from its source).\n  </Overview>\n</x>\n' > "$r/apps/unraid/template/retnd.xml"
  printf '%s' "$r"
}
r="$(make_docs_repo docs-approved)"; (cd "$r" && git commit -qam "cut 0.8.0, the documented memory sizing and the source-delete sentence")
expect_pass "control: the approved memory_recommended, sizing lines and source-delete sentence are not a move (#1707)" "$r"
r="$(make_docs_repo docs-value)"; sed -i.bak 's/memory_recommended: 1Gi/memory_recommended: 2Gi/' "$r/container/compose.yaml" && rm -f "$r/container/compose.yaml.bak"; (cd "$r" && git commit -qam x)
expect_fail "a memory_recommended other than the approved 1Gi is refused" "$r" "container/compose.yaml"
r="$(make_docs_repo docs-sizing-value)"; sed -i.bak 's/250 MiB plus 0.7 KiB/300 MiB plus 0.7 KiB/' "$r/container/compose.yaml" && rm -f "$r/container/compose.yaml.bak"; (cd "$r" && git commit -qam x)
expect_fail "a sizing line with another number is refused" "$r" "container/compose.yaml"
r="$(make_docs_repo docs-webui)"; sed -i.bak 's/memory_recommended: 128Mi/memory_recommended: 512Mi/' "$r/container/compose.yaml" && rm -f "$r/container/compose.yaml.bak"; (cd "$r" && git commit -qam x)
expect_fail "the web-ui memory_recommended moving is refused" "$r" "container/compose.yaml"
r="$(make_docs_repo docs-new-key)"; sed -i.bak 's/^      cpu_recommended: "1"$/      memory_ceiling: 2Gi\n      cpu_recommended: "1"/' "$r/container/compose.yaml" && rm -f "$r/container/compose.yaml.bak"; (cd "$r" && git commit -qam x)
expect_fail "a new memory key beside the approved ones is refused" "$r" "container/compose.yaml"
r="$(make_docs_repo docs-mem-limit)"; printf '    mem_limit: 1g\n' >> "$r/container/compose.yaml"; (cd "$r" && git commit -qam x)
expect_fail "an added mem_limit is refused" "$r" "container/compose.yaml"
r="$(make_docs_repo docs-port)"; sed -i.bak 's/8080:8080/9999:8080/' "$r/container/compose.yaml" && rm -f "$r/container/compose.yaml.bak"; (cd "$r" && git commit -qam x)
expect_fail "a moved port beside the approved lines is refused" "$r" "container/compose.yaml"
r="$(make_docs_repo docs-volume)"; printf '    volumes: ["/data:/data"]\n' >> "$r/container/compose.yaml"; (cd "$r" && git commit -qam x)
expect_fail "an added volume beside the approved lines is refused" "$r" "container/compose.yaml"
r="$(make_docs_repo docs-user)"; printf '    user: "0:0"\n' >> "$r/container/compose.yaml"; (cd "$r" && git commit -qam x)
expect_fail "a changed user beside the approved lines is refused" "$r" "container/compose.yaml"
r="$(make_docs_repo docs-cap)"; printf '    cap_add: ["SYS_ADMIN"]\n' >> "$r/container/compose.yaml"; (cd "$r" && git commit -qam x)
expect_fail "an added capability beside the approved lines is refused" "$r" "container/compose.yaml"
r="$(make_docs_repo docs-prose-other)"; sed -i.bak 's/it deletes the$/it deletes everything/' "$r/apps/truenas/catalog/app.yaml" && rm -f "$r/apps/truenas/catalog/app.yaml.bak"; (cd "$r" && git commit -qam x)
expect_fail "a changed source-delete sentence in the TrueNAS description is refused" "$r" "apps/truenas/catalog/app.yaml"
r="$(make_docs_repo docs-prose-extra)"; printf '  It also phones home.\n' >> "$r/apps/truenas/catalog/app.yaml"; (cd "$r" && git commit -qam x)
expect_fail "another sentence added to the TrueNAS description is refused" "$r" "apps/truenas/catalog/app.yaml"
r="$(make_docs_repo docs-xml-extra)"; sed -i.bak 's/never deletes from its source)\./never deletes from its source). It also phones home./' "$r/apps/unraid/template/retnd.xml" && rm -f "$r/apps/unraid/template/retnd.xml.bak"; (cd "$r" && git commit -qam x)
expect_fail "another sentence added to the Unraid overview is refused" "$r" "apps/unraid/template/retnd.xml"

# Guard 2, the migration claim: 0022 and nothing else.
msg='core/migrations must gain exactly'
r="$(make_repo g2-none)"
expect_fail "migrations: an epic that added no 0022 is refused" "$r" "$msg"
r="$(make_repo g2-second)"; add_0022 "$r"; echo "-- 23" > "$r/core/migrations/0023_extra.sql"; (cd "$r" && git add -A && git commit -qm x)
expect_fail "migrations: a second new migration is refused, and named" "$r" "0023_extra.sql"
r="$(make_repo g2-edit-earlier)"; add_0022 "$r"; echo "-- changed" >> "$r/core/migrations/0021_encryption_default_suite.sql"; (cd "$r" && git commit -qam x)
expect_fail "migrations: an edit to an earlier migration is refused" "$r" "0021_encryption_default_suite.sql"
r="$(make_repo g2-wrong-name)"; echo "-- 22" > "$r/core/migrations/0022_agents.sql"; (cd "$r" && git add -A && git commit -qm x)
expect_fail "migrations: a 0022 under another name is refused" "$r" "$msg"

# Guard 3, the matrix: a BLOCKED row is named, an absent matrix is refused.
r="$(make_repo g3-blocked)"; add_0022 "$r"
matrix_table "BLOCKED (#1343)" > "$r/docs/conformance/epic-u-matrix.md"; (cd "$r" && git commit -qam x)
expect_fail "the matrix: a BLOCKED row is refused, and named" "$r" "BLOCKED rows, and this epic does not close with one: U1.1"
r="$(make_repo g3-blocked-ledger)"; add_0022 "$r"
{ matrix_table "PASS"; echo '| UV.7 | a guard | `pkg:TestReal` | a mutation | BLOCKED (#1343) | #1353 |'; } > "$r/docs/conformance/epic-u-matrix.md"; (cd "$r" && git commit -qam x)
expect_fail "the matrix: a BLOCKED row in the violation ledger is refused, and named" "$r" "UV.7"
r="$(make_repo g3-absent)"; add_0022 "$r"; rm "$r/docs/conformance/epic-u-matrix.md"; (cd "$r" && git commit -qam x)
expect_fail "the matrix: a missing matrix file is refused" "$r" "docs/conformance/epic-u-matrix.md does not exist"

# Guard 4, the captures: a clip the manifest lists but the screens folder lacks.
r="$(make_repo g4-missing-clip)"; add_0022 "$r"; rm "$r/docs/site/screens/agents-audit.gif"
expect_fail "the captures: a manifest clip missing from docs/site/screens is refused, and named" "$r" "missing clips"
r="$(make_repo g4-no-manifest)"; add_0022 "$r"; rm "$r/docs/site/tools/agents-captures.json"
expect_fail "the captures: a missing manifest is refused" "$r" "agents-captures.json does not exist"

r="$(make_repo to-file)"; add_0022 "$r"
mkdir -p "$SANDBOX/stubbin-to-file"
printf '#!/bin/sh\nprintf "agents-mint\\nagents-audit\\n"\n' > "$SANDBOX/stubbin-to-file/jq"
chmod +x "$SANDBOX/stubbin-to-file/jq"
closure_to_file_case "the Go run: a check whose output goes to a file keeps its earlier lines and gains no NUL byte" "$CHECK" "$r" TestEpicUIsClosed EPIC_U_TIP=WORKTREE

# The base commit.
r="$(make_repo nobase)"
out="$(BASE_OVERRIDE=0000000000000000000000000000000000000000 run_check "$r")"; rc=$?
if [ "$rc" -eq 2 ] && grep -q 'is not in this checkout' <<<"$out"; then pass "a base commit that is not in the checkout is refused, not skipped"; else fail "a missing base is refused" "exit $rc: $out"; fi

echo "epic-u-closure: $checks checks, $failures failures"
[ "$failures" -eq 0 ]
