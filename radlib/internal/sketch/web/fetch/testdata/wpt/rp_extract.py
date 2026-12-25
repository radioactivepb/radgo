"""Extract WPT referrer-policy fetch scenarios into a JSON table.

usage: python3 -I rp_extract.py WPT_ROOT WPT_COMMIT > referrer-policy.json
"""
import json, os, re, sys
root, commit = sys.argv[1], sys.argv[2]
base = os.path.join(root, "referrer-policy")
out = []
lengths = {"": 0, "4K": 4096, "4K+1": 4097, "4K-1": 4095}
for prefix, length in sorted(lengths.items()):
    gen = os.path.join(base, prefix, "gen") if prefix else os.path.join(base, "gen")
    for delivery in ("top.http-rp", "top.meta"):
        d = os.path.join(gen, delivery)
        if not os.path.isdir(d):
            continue
        for policy in sorted(os.listdir(d)):
            for name in sorted(os.listdir(os.path.join(d, policy))):
                if not re.fullmatch(r"fetch\.https?\.html", name):
                    continue
                path = os.path.join(d, policy, name)
                text = open(path).read()
                m = re.search(r"TestCase\(\s*(\[.*?\])\s*,\s*new SanityChecker", text, re.S)
                for sc in json.loads(m.group(1)):
                    if sc["source_context_list"] or sc["subresource_policy_deliveries"]:
                        continue
                    exp = sc["expectation"]
                    if length == 4097:
                        exp = "origin"  # 4K+1/generic/test-case.sub.js overrides it
                    out.append({
                        "file": os.path.relpath(path, root),
                        "policy": "" if policy == "unset" else policy,
                        "length": length,
                        "source_scheme": sc["source_scheme"],
                        "origin": sc["origin"],
                        "redirection": sc["redirection"],
                        "expectation": exp,
                    })
print('{"source": %s,' % json.dumps("web-platform-tests/wpt@" + commit + " referrer-policy/{,4K,4K+1,4K-1}/gen/top.{http-rp,meta}/*/fetch.*.html"))
print('"scenarios": [')
print(",\n".join(json.dumps(x, sort_keys=True) for x in out))
print("]}")
