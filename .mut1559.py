
import subprocess, sys
from dataclasses import dataclass, field
PLANT = "// PLANTED VIOLATION (scripts/bdtools/encryption/selftest.py): "
@dataclass
class Control:
    label: str
    rows: tuple
    plants: list
    pkg: str
    names: list = field(default_factory=list)
    build: str = ""
    timeout: str = "15m"
    module: str = "core"
    cmd: list = field(default_factory=list)
    needles: list = field(default_factory=list)
    links: list = field(default_factory=list)
g = {"Control": Control, "PLANT": PLANT}
exec(compile(open("scripts/bdtools/encryption/controls_n_docs.py").read(), "controls", "exec"), g)
want = sys.argv[1] if len(sys.argv) > 1 else ""
def run(pkg, names):
    p = subprocess.run(["go","test",pkg,"-run","^("+"|".join(names)+")$","-count=1"], cwd="core", capture_output=True, text=True)
    return p.returncode, (p.stdout + p.stderr)
n = 0; bad = 0
for c in g["CONTROLS"]:
    if not any(x.endswith("_1559") for x in c.names): continue
    if want and not c.label.startswith(want): continue
    saved = {}
    for f, old, new in c.plants:
        cur = open(f).read()
        if f not in saved: saved[f] = cur
        assert cur.count(old) == 1, ("STALE", f, old)
        open(f, "w").write(cur.replace(old, new, 1))
    rc, out = run(c.pkg, c.names)
    for f, d in saved.items():
        open(f, "w").write(d)
    rc2, out2 = run(c.pkg, c.names)
    n += 1
    msgs = [l.strip()[:170] for l in out.splitlines() if "_test.go" in l][:1]
    ok = rc != 0 and rc2 == 0
    if not ok: bad += 1
    print(("OK  " if ok else "BAD ") + c.label)
    for m in msgs: print("    " + m)
    if not ok: print("    red rc=%d green rc=%d" % (rc, rc2)); print(out2[-600:])
print("controls run:", n, "bad:", bad)
