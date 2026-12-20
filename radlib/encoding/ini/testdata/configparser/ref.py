# Parses every file in a directory with Python's configparser (defaults, no
# interpolation, no strict mode, bare keys allowed) and writes JSON lines:
# python3 -I ref.py IN_DIR OUT.jsonl
import configparser, json, os, sys
out = open(sys.argv[2], 'w')
for f in sorted(os.listdir(sys.argv[1])):
    b = open(os.path.join(sys.argv[1], f), 'rb').read()
    r = {"f": f}
    try:
        text = b.decode('utf-8')
        cp = configparser.RawConfigParser(allow_no_value=True, strict=False, interpolation=None,
                                          default_section="\x00none", comment_prefixes=('#', ';'),
                                          inline_comment_prefixes=None, delimiters=('=', ':'))
        cp.optionxform = str
        cp.read_string(text)
        r["ok"] = True
        r["v"] = {s: dict(cp._sections[s]) for s in cp._sections}
        r["v"].pop('__name__', None)
        for s in r["v"].values(): s.pop('__name__', None)
    except (configparser.Error, UnicodeDecodeError) as e:
        r["ok"] = False
        r["err"] = type(e).__name__
    out.write(json.dumps(r) + "\n")
