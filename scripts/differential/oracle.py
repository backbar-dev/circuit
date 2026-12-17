# Machine's verdicts on the differential cases. It reads cases as JSON on
# stdin ({"decl", "dec"} each), samples one case in every <step> (and keeps
# every case of the extra file whole), judges each with Machine's
# backbarlib.check_files, and writes the corpus as JSON on stdout.
# Usage: python3 -I oracle.py <machine>/scripts/server <commit> <step> <extra.json>
import json, sys, tempfile
from pathlib import Path

sys.path.insert(0, sys.argv[1])
import backbarlib as bl  # noqa: E402

commit, step, extra = sys.argv[2], int(sys.argv[3]), sys.argv[4]
cases = json.load(sys.stdin)[::step] + json.load(open(extra))
v = bl.Validator()
d = Path(tempfile.mkdtemp())
out = []
for c in cases:
    p = d / "backbar.yaml"
    p.write_bytes(c["decl"].encode("utf-8", "surrogatepass"))
    q = None
    if c.get("dec") is not None:
        q = d / "backbar-decisions.yaml"
        q.write_bytes(c["dec"].encode("utf-8", "surrogatepass"))
    # check: the pair, or the declaration with no decisions file. file: the
    # declaration alone, less the refusals of A4's forms, as CheckFile.
    check = bl.check_files(p, q, v).errors
    file = [e for e in bl.check_files(p, None, v).errors if "third-party form" not in e]
    out.append({"decl": c["decl"], "dec": c.get("dec"), "check": bool(check), "file": bool(file)})
json.dump({"commit": commit, "cases": out}, sys.stdout)
