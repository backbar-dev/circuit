# Mutant generator for the differential test of backbar/declaration, from the
# review of Circuit #39. It reads Machine's valid examples and writes, as
# JSON on stdout, every tree and text mutant of each file and each pair.
# Usage: python3 -I gen.py <examples-dir> > cases.json
import json, sys, os, copy, random, yaml
from pathlib import Path
random.seed(1)
EX = Path(sys.argv[1])
bases = []
for p in sorted((EX/"valid").rglob("*.backbar.yaml")):
    decl = p.read_text()
    stem = p.name[:-len(".backbar.yaml")]
    dp = p.with_name(stem + ".backbar-decisions.yaml")
    decs = [dp] if dp.exists() else []
    if not decs and p.parent != EX/"valid":
        # Preserve the corpus's south-before-north order on every filesystem.
        decs = sorted(p.parent.glob("*.backbar-decisions.yaml"), reverse=True)
    bases.append((str(p.relative_to(EX)), decl, None))
    for d in decs:
        bases.append((str(p.relative_to(EX))+"+"+d.name, decl, d.read_text()))

def paths(node, pre=()):
    yield pre
    if isinstance(node, dict):
        for k, v in node.items():
            yield from paths(v, pre+(k,))
    elif isinstance(node, list):
        for i, v in enumerate(node):
            yield from paths(v, pre+(i,))

def get(n, p):
    for k in p: n = n[k]
    return n
def setp(n, p, v):
    get(n, p[:-1])[p[-1]] = v
def delp(n, p):
    del get(n, p[:-1])[p[-1]]

LOOK = ["аuth", "auth", "AUTH", "auth-x", "caddy", "ci-smoke", "deploy-x", "egress-a", "ﬁle", "a\u200bb", "x"*64, "x"*63, "", " ", "a b", "../x", "/", "*", "-x", "x-", "Ⅰ", "ａ", "\u00e9", "postgres", "template0"]
VALS = [None, True, False, 0, -1, 1, 2**63, 10**18, 99999999999, [], {}, [None], {"zz": 1}, "x", "0", "any", "GET", "get", "public", "health", "admin", "root", "/", "/*", "/**", "*"]
def tree_mutants(doc):
    out = []
    ps = [p for p in paths(doc) if p]
    for p in ps:
        m = copy.deepcopy(doc); delp(m, p); out.append(m)
        v = get(doc, p)
        cands = list(VALS) + LOOK
        if isinstance(v, str):
            cands += [v.upper(), v+"\u2028", v+" ", " "+v, v+"x"*70, v.replace("a","а"), v+"/..", v+"*", v[:-1], v+"\u200b", v*2]
        if isinstance(v, int) and not isinstance(v, bool):
            cands += [v+1, v-1, v*1000, -v]
        if isinstance(v, list) and v:
            cands += [v+v, v[:1]*2, v+[v[0]]]
        for c in random.sample(cands, min(len(cands), 14)):
            m = copy.deepcopy(doc); setp(m, p, c); out.append(m)
        if isinstance(v, dict):
            for k in ["unknown", "x-ext", "Name", "name ", "\u0430"]:
                m = copy.deepcopy(doc); get(m, p)[k] = "x"; out.append(m)
            for k in list(v.keys())[:3]:
                for alt in [k.upper(), k.replace("e","е"), k+" "]:
                    m = copy.deepcopy(doc); g = get(m, p); g[alt] = g.pop(k); out.append(m)
    for k in ["unknown", "Name"]:
        m = copy.deepcopy(doc); m[k] = "x"; out.append(m)
    return out

def dump(d): return yaml.safe_dump(d, sort_keys=False, allow_unicode=True)

WEIRD = ["1_0.5", "0b1_0", "1__0", "1.0_0", ".5_5", "1:2", "0o7", "1e3", "+1", "0x1F", "~", "Null", "=", "<<", "! x", "!!str x", "&a x", "1.5e3", "-0b1", "0b1_", "1_", "190:20:30", "2001-12-14", "2001-12-14t21:59:43.10-05:00", "y", "n", "On", "0_7", "08", "09.5", "-.inf", ".NaN", "1.", "+.5", "._", "0x_1", "1,000", "TRUE", "nO"]
def text_mutants(text):
    out = []
    lines = text.split("\n")
    idx = [i for i,l in enumerate(lines) if ":" in l and not l.lstrip().startswith("#") and l.split(":",1)[1].strip() and not l.split(":",1)[1].strip().startswith(("[","{","|",">"))]
    for i in random.sample(idx, min(len(idx), 6)):
        k = lines[i].split(":",1)[0]
        for w in WEIRD:
            L = list(lines); L[i] = k + ": " + w; out.append("\n".join(L))
    li = [i for i,l in enumerate(lines) if l.strip().startswith("- ") and ":" not in l]
    for i in random.sample(li, min(len(li), 3)):
        ind = lines[i][:len(lines[i])-len(lines[i].lstrip())]
        for w in WEIRD:
            L = list(lines); L[i] = ind + "- " + w; out.append("\n".join(L))
    # comments with unicode line breaks smuggling keys
    for br in ["\u2028", "\u2029", "\x85"]:
        out.append(text + "# c" + br + "zzz: 1\n")
        out.append(text.replace("\n", " # c" + br + "unknown: 1\n", 1))
        out.append(text + "#" + br + "\n")
    out.append("\ufeff" + text)
    out.append(text + "\ufeff")
    out.append(text.replace("\n", "\n\ufeff", 1))
    out.append("%YAML 1.1\n---\n" + text)
    out.append("%YAML 1.2\n---\n" + text)
    out.append("---\n" + text + "...\n")
    out.append(text + "---\n")
    out.append(text + "...\n---\n")
    out.append(text.replace(": ", ":\t", 1))
    out.append(text + "a: &x [1]\nb: *x\n")
    out.append(text + "<<: {x: 1}\n")
    out.append(text + "? [a]\n: 1\n")
    out.append(text + "? |\n  name\n: dup\n")
    out.append(text + "\"n\\x61me\": dup\n")
    out.append(text + "'name': dup\n")
    out.append(text + "name : dup\n")
    out.append(text + "x: " + "[" * 40 + "]" * 40 + "\n")
    out.append(text + "x:\n" + "".join("  " * i + "a:\n" for i in range(1, 40)) + "  " * 40 + "b: 1\n")
    out.append(text + "x: " + "a" * 300000 + "\n")
    out.append(text + "# " + "a" * 262000 + "\n")
    lol = "a: &a [x,x,x,x,x,x,x,x,x]\n" + "".join(f"{chr(98+i)}: &{chr(98+i)} [*{chr(97+i)},*{chr(97+i)},*{chr(97+i)},*{chr(97+i)},*{chr(97+i)},*{chr(97+i)},*{chr(97+i)},*{chr(97+i)},*{chr(97+i)}]\n" for i in range(8))
    out.append(lol)
    out.append(text + lol)
    out.append(text + "title: x\n")
    return out

cases = []
for name, decl, dec in bases:
    doc = yaml.safe_load(decl)
    for m in tree_mutants(doc):
        cases.append({"base": name, "decl": dump(m), "dec": dec})
    for t in text_mutants(decl):
        cases.append({"base": name, "decl": t, "dec": dec})
    if dec is not None:
        ddoc = yaml.safe_load(dec)
        for m in tree_mutants(ddoc):
            cases.append({"base": name+"[dec]", "decl": decl, "dec": dump(m)})
        for t in text_mutants(dec):
            cases.append({"base": name+"[dec]", "decl": decl, "dec": t})
# dedupe
seen=set(); uniq=[]
for c in cases:
    k=(c["decl"], c["dec"])
    if k in seen: continue
    seen.add(k); uniq.append(c)
json.dump(uniq, sys.stdout)
print(len(bases), len(uniq), file=sys.stderr)
