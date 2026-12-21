#!/usr/bin/env bash
set -uo pipefail

root="${ENGINE_DEFAULT_ROOT:-$(cd "$(dirname "$0")/../.." && pwd)}"
cd "$root" || exit 2

files="$(git ls-files --cached --others --exclude-standard -- '*.md' '*.html' | grep -v -E '(^|/)node_modules/')"

python3 - "$files" <<'PY'
import re, sys

records = [
    (re.compile(r"^docs/adr/0018-[^/]*\.md$"), "ADR 0018, the record of what was decided then"),
    (re.compile(r"^docs/adr/0037-[^/]*\.md$"), "ADR 0037, the decision that reverses ADR 0018 and quotes it"),
    (re.compile(r"^docs/EPIC-[^/]*\.md$"), "an epic specification, which records the state it was written against"),
    (re.compile(r"^docs/design/"), "a design note, which quotes the copy it replaces"),
    (re.compile(r"^docs/conformance/"), "a conformance matrix, whose rows quote the claim and its plant"),
]
claims = [
    re.compile(r"\boff by default\b"),
    re.compile(r"\bdisabled by default\b"),
    re.compile(r"\bdefaults? to off\b"),
    re.compile(r"\b(?:is|are|stays|ships|starts|remains) (?:turned |switched )?off (?:until|unless)\b"),
    re.compile(r"\boff until (?:you|an operator|the operator|somebody|someone) turns? it on\b"),
    re.compile(r"\bnot (?:turned|switched) on (?:by default|for this deployment)\b"),
]
stale_claims = [
    re.compile(r"\bthe first set (?:has|have|needs?) to be an artifact set\b"),
    re.compile(r"\bfirst set must be an artifact set\b"),
]
subject = re.compile(r"\b(?:incremental|kopia|snapshot engine)\b")
tag = re.compile(r"<[^>]+>")
emphasis = re.compile(r"[*_`]+")
space = re.compile(r"\s+")

def paragraphs(text):
    start, lines = None, []
    for number, line in enumerate(text.split("\n"), 1):
        if line.strip():
            if start is None:
                start = number
            lines.append(line)
            continue
        if lines:
            yield start, " ".join(lines)
        start, lines = None, []
    if lines:
        yield start, " ".join(lines)

def unreleased(text):
    match = re.search(r"^## \[Unreleased\][^\n]*\n", text, re.MULTILINE)
    if not match:
        return ""
    rest = text[match.end():]
    end = re.search(r"^## \[", rest, re.MULTILINE)
    head = text[: match.end()].count("\n")
    return "\n" * head + (rest[: end.start()] if end else rest)

found = []
stale = []
for name in sys.argv[1].split("\n"):
    if not name or any(pattern.search(name) for pattern, _ in records):
        continue
    try:
        with open(name, encoding="utf-8", errors="replace") as fh:
            text = fh.read()
    except OSError:
        continue
    if name == "CHANGELOG.md":
        text = unreleased(text)
    for line, paragraph in paragraphs(text):
        plain = space.sub(" ", emphasis.sub("", tag.sub(" ", paragraph))).lower()
        if not subject.search(plain):
            continue
        for claim in claims:
            hit = claim.search(plain)
            if hit:
                found.append("%s:%d: %s" % (name, line, plain[max(0, hit.start() - 60): hit.end() + 60].strip()))
                break
    for line, paragraph in paragraphs(text):
        plain = space.sub(" ", emphasis.sub("", tag.sub(" ", paragraph))).lower()
        for claim in stale_claims:
            hit = claim.search(plain)
            if hit:
                stale.append("%s:%d: %s" % (name, line, plain[max(0, hit.start() - 60): hit.end() + 60].strip()))
                break

if stale:
    print("engine-default-wording: FAIL these documents still say the first set has to be an artifact set, and since #1776 the first create declares the repository domain it names:", file=sys.stderr)
    for f in stale:
        print("    " + f, file=sys.stderr)
if found:
    print("engine-default-wording: FAIL these documents still say the incremental engine is off by default, and since #1702 it is on unless the file or RETND_INCREMENTAL_ENGINE turns it off:", file=sys.stderr)
    for f in found:
        print("    " + f, file=sys.stderr)
if found or stale:
    sys.exit(1)
print("engine-default-wording: ok   no document says the incremental engine is off by default, outside ADR 0018 and the records that quote it")
PY
