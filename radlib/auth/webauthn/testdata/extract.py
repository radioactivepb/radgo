# Extracts the WebAuthn Level 3 test vectors (section 16 of index.bs in
# github.com/w3c/webauthn) into spec_vectors.json.
# python3 -I extract.py /path/to/webauthn/index.bs > spec_vectors.json
import json, re, sys
src = open(sys.argv[1]).read()
start = src.index("# Test Vectors # {#sctn-test-vectors}")
end = src.index("## Test Vectors for [=WebAuthn Extensions=]")
body = src[start:end]
out = {"cases": []}
for sec in re.split(r"\n## ", body)[1:]:
    title, _, rest = sec.partition(" ##")
    vals = re.findall(r"^(\w+) = h'([0-9a-f]*)'", rest, re.M)
    if title.startswith("Attestation trust root"):
        out["attestation_ca_cert"] = dict(vals)["attestation_ca_cert"]
        continue
    reg, _, auth = rest.partition("[=authentication ceremony|Authentication=]")
    r = dict(re.findall(r"^(\w+) = h'([0-9a-f]*)'", reg, re.M))
    a = dict(re.findall(r"^(\w+) = h'([0-9a-f]*)'", auth, re.M))
    out["cases"].append({"title": title, "registration": r, "authentication": a})
json.dump(out, sys.stdout, indent=1)
