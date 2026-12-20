# Regenerates fts5.json: a random corpus, queries, and SQLite FTS5's bm25()
# scores for them. Run: python3 gen_fts5.py > fts5.json
import json, random, sqlite3

random.seed(7)
words = ("apple banana cherry date elder fig grape honeydew kiwi lemon mango "
         "nectarine olive papaya quince raspberry strawberry tangerine ugli "
         "vanilla watermelon yam zucchini apricot blueberry cantaloupe "
         "café crème naïve résumé Ångström straße").split()
weights = [max(1, 30 - 2 * i) for i in range(len(words))]

def text(n):
    return " ".join(random.choices(words, weights=weights, k=n))

docs = [{"id": "d%d" % i, "title": text(random.randint(0, 6)), "body": text(random.randint(1, 30))}
        for i in range(200)]
db = sqlite3.connect(":memory:")
db.execute('create virtual table t using fts5(title, body, tokenize="unicode61 remove_diacritics 2")')
for i, d in enumerate(docs):
    db.execute("insert into t(rowid, title, body) values(?,?,?)", (i, d["title"], d["body"]))

queries = []
def add(q, fts=None, w=(1.0, 1.0)):
    rows = db.execute("select rowid, -bm25(t, ?, ?) from t where t match ?", (w[0], w[1], fts or q)).fetchall()
    queries.append({"query": q, "weights": {"title": w[0], "body": w[1]},
                    "hits": {"d%d" % r: s for r, s in rows}})

# Not "strasse": unicode61 keeps ß, DefaultTokenizer folds it to ss.
for w in words[:12] + ["cafe", "resume", "angstrom"]:
    add(w)
    add(w, w=(3.0, 1.0))
for a, b in [("apple", "banana"), ("kiwi", "lemon"), ("fig", "olive"), ("cherry", "zucchini")]:
    add(a + " " + b)
    add(a + " OR " + b, fts=a + " OR " + b)
    add(a + " -" + b, fts=a + " NOT " + b)
    add('"%s %s"' % (a, b))
    add("title:" + a, fts="title:" + a)
    add("title:" + a + " " + b, fts="title:" + a + " " + b, w=(2.0, 0.5))
for p in ["ap", "b", "ch", "str", "caf"]:
    add(p + "*")
add('"apple ba"*', fts='"apple ba"*')
add("(apple OR banana) cherry", fts="(apple OR banana) AND cherry")
add('"apple banana cherry"')
json.dump({"docs": docs, "queries": queries}, __import__("sys").stdout, ensure_ascii=False)
