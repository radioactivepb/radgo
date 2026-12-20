"""Make random SQLite databases and their expected contents.

usage: python3 -I gen.py OUT_DIR SEED COUNT

For every database writes NNNNN.db (and NNNNN.db-wal for databases in WAL
mode, copied while the writer is still open) and NNNNN.json, which holds the
page size, encoding and, for each table, its column names and rows as read by
SQLite itself. Values are tagged: ["n"], ["i","123"], ["f","<hex of float64>"],
["t","text"], ["b","<hex>"]. Virtual generated columns are null: they are not
stored in the file.
"""
import json, os, random, shutil, sqlite3, struct, sys

out, seed, count = sys.argv[1], int(sys.argv[2]), int(sys.argv[3])
os.makedirs(out, exist_ok=True)

TYPES = ["INTEGER", "TEXT", "REAL", "BLOB", "NUMERIC", "", "VARCHAR(20)", "DOUBLE PRECISION",
         "INT", "BOOLEAN", "DATETIME", "UNSIGNED BIG INT", "CLOB", "FLOAT"]
INTS = [0, 1, -1, 127, -128, 128, 32767, -32768, 32768, 8388607, 8388608, -8388609,
        2**31 - 1, -2**31, 2**31, 2**47 - 1, 2**47, -2**47 - 1, 2**63 - 1, -2**63]
WORDS = ["alpha", "beta", "gamma", "déjà", "日本語", "\U0001f600", "", " ", "it's", 'q"uote',
         "a" * 100, "line\nbreak", "tab\there", "NUL-free"]


def ident(r, i):
    base = r.choice(["t", "col", "name", "x y", 'we"ird', "ключ", "select", "a-b", "tbl", "C"])
    return f"{base}{i}"


def q(s):
    return '"' + s.replace('"', '""') + '"'


def value(r, typ):
    k = r.random()
    if k < 0.1:
        return None
    if k < 0.4:
        return r.choice(INTS) if r.random() < .5 else r.randint(-10**6, 10**6)
    if k < 0.55:
        return r.choice([0.0, -0.0, 1.5, 1e300, -1e-300, 3.14159, float("inf"), float("-inf"), r.random() * 1e6])
    if k < 0.8:
        n = r.choice([0, 1, 5, 50, 500, 3000, 20000]) if r.random() < .15 else r.randint(0, 40)
        if r.random() < .5:
            return r.choice(WORDS) + "".join(r.choice("abcdefgh é中") for _ in range(n))
        return "".join(r.choice("abcdefgh é中") for _ in range(n))
    n = r.choice([0, 1, 7, 100, 2000, 15000]) if r.random() < .3 else r.randint(0, 30)
    return bytes(r.getrandbits(8) for _ in range(n))


def tagged(v):
    if v is None:
        return ["n"]
    if isinstance(v, int):
        return ["i", str(v)]
    if isinstance(v, float):
        return ["f", struct.pack(">d", v).hex()]
    if isinstance(v, str):
        return ["t", v]
    return ["b", bytes(v).hex()]


for n in range(count):
    r = random.Random(seed * 1000003 + n)
    path = os.path.join(out, f"{n:05d}.db")
    for p in (path, path + "-wal", path + "-shm"):
        if os.path.exists(p):
            os.remove(p)
    ps = r.choice([512, 1024, 2048, 4096, 4096, 8192, 16384, 32768, 65536])
    enc = r.choice(["UTF-8", "UTF-8", "UTF-16le", "UTF-16be"])
    wal = r.random() < 0.25
    con = sqlite3.connect(path, isolation_level=None)
    con.execute(f"PRAGMA page_size={ps}")
    con.execute(f"PRAGMA encoding='{enc}'")
    if r.random() < .2:
        con.execute("PRAGMA auto_vacuum=%d" % r.choice([1, 2]))
    if r.random() < .3:
        con.execute("PRAGMA user_version=%d" % r.randint(-5, 10**6))
    if wal:
        con.execute("PRAGMA journal_mode=WAL")
        con.execute("PRAGMA wal_autocheckpoint=0")
    tables = []
    for ti in range(r.randint(1, 4)):
        tname = ident(r, ti)
        ncol = r.randint(1, 7)
        names = []
        for ci in range(ncol):
            nm = ident(r, ci)
            while nm.lower() in [x.lower() for x in names]:
                nm += "z"
            names.append(nm)
        types = [r.choice(TYPES) for _ in names]
        wr = r.random() < .2
        pkmode = r.choice(["alias", "alias", "none", "single", "composite"]) if not wr else r.choice(["single", "composite"])
        cols = []
        for i, nm in enumerate(names):
            d = q(nm) + (" " + types[i] if types[i] else "")
            cols.append(d)
        extra = []
        pkcols = []
        if pkmode == "alias":
            types[0] = "INTEGER"
            cols[0] = q(names[0]) + " INTEGER PRIMARY KEY" + r.choice(["", " AUTOINCREMENT", " ASC"])
            pkcols = [0]
        elif pkmode == "single":
            cols[0] += " PRIMARY KEY"
            pkcols = [0]
        elif pkmode == "composite" and ncol >= 2:
            pkcols = r.sample(range(ncol), r.randint(2, min(3, ncol)))
            extra.append("PRIMARY KEY(" + ", ".join(q(names[i]) for i in pkcols) + ")")
        elif pkmode == "composite":
            cols[0] += " PRIMARY KEY"
            pkcols = [0]
        gen = []
        if r.random() < .25 and ncol >= 2 and not wr:
            # a generated column over the first one
            gname = ident(r, 99)
            kind = r.choice(["VIRTUAL", "STORED", ""])
            cols.append(f"{q(gname)} {r.choice(['INTEGER', 'TEXT', ''])} GENERATED ALWAYS AS (length({q(names[1 if ncol > 1 else 0])})) {kind}".strip())
            gen.append((gname, kind or "VIRTUAL"))
        elif r.random() < .1:
            gname = ident(r, 98)
            cols.append(f"{q(gname)} AS ({q(names[0])}) STORED")
            gen.append((gname, "STORED"))
        if r.random() < .3:
            cols[-1 if not gen else 0] += " NOT NULL DEFAULT 7" if False else ""
        sql = f"CREATE TABLE {q(tname)} (" + ", ".join(cols + extra) + ")"
        opts = []
        if wr:
            opts.append("WITHOUT ROWID")
        if opts:
            sql += " " + ", ".join(opts)
        try:
            con.execute(sql)
        except sqlite3.Error as e:
            continue
        tables.append((tname, names, wr, pkcols, gen))
        # rows
        ins = [q(x) for x in names]
        sqlins = f"INSERT OR REPLACE INTO {q(tname)} ({', '.join(ins)}) VALUES ({', '.join('?' * len(names))})"
        con.execute("BEGIN")
        for _ in range(r.choice([0, 1, 5, 40, 200, 800])):
            vals = [value(r, t) for t in types]
            if pkmode == "alias" and r.random() < .7:
                vals[0] = r.choice([None, r.randint(-100, 10**6), r.choice(INTS)]) if r.random() < .8 else None
                if isinstance(vals[0], int) and abs(vals[0]) > 2**62:
                    vals[0] = r.randint(-5, 5)
            if wr or pkmode == "single":
                for pi in pkcols:
                    if vals[pi] is None:
                        vals[pi] = r.randint(0, 10**9)
            try:
                con.execute(sqlins, vals)
            except sqlite3.Error:
                pass
        if con.in_transaction:
            con.execute("COMMIT")
        # indexes
        for ii in range(r.randint(0, 2)):
            cs = r.sample(names, r.randint(1, min(2, len(names))))
            expr = [q(c) for c in cs]
            if r.random() < .2:
                expr[0] = f"lower({expr[0]})" if False else expr[0] + " COLLATE NOCASE"
            where = ""
            if r.random() < .2:
                where = f" WHERE {q(cs[0])} IS NOT NULL"
            try:
                con.execute(f"CREATE {r.choice(['', 'UNIQUE '])}INDEX {q(tname + '_i' + str(ii))} ON {q(tname)} ({', '.join(expr)}){where}")
            except sqlite3.Error:
                pass
        # churn
        if r.random() < .5:
            try:
                con.execute(f"DELETE FROM {q(tname)} WHERE rowid % 3 = 0" if not wr else f"DELETE FROM {q(tname)} WHERE 1 AND random() % 3 = 0")
            except sqlite3.Error:
                pass
        # ALTER ADD COLUMN with defaults
        if r.random() < .3 and not wr:
            try:
                nm = ident(r, 50)
                dflt = r.choice(["DEFAULT 5", "DEFAULT 'x y'", "DEFAULT -2.5", "DEFAULT NULL", "DEFAULT (7)", "DEFAULT TRUE",
                                 "DEFAULT '12'", "DEFAULT 0x10", "DEFAULT (1+1)", ""])
                ty = r.choice(["INTEGER", "TEXT", "REAL", "NUMERIC", "BLOB", ""])
                con.execute(f"ALTER TABLE {q(tname)} ADD COLUMN {q(nm)} {ty} {dflt}")
                names.append(nm)
                types.append(ty)
                tables[-1] = (tname, names, wr, pkcols, gen)
                if r.random() < .5:
                    con.execute(f"INSERT INTO {q(tname)} ({q(names[-1])}) VALUES (NULL)")
            except sqlite3.Error:
                pass
    if r.random() < .3:
        try:
            con.execute("CREATE VIEW v AS SELECT 1")
            con.execute("CREATE TRIGGER trg AFTER INSERT ON " + q(tables[0][0]) + " BEGIN SELECT 1; END")
        except Exception:
            pass
    # expected contents
    exp = {"page_size": ps, "encoding": enc, "tables": {}}
    for (name,) in con.execute("SELECT name FROM sqlite_schema WHERE type='table' AND sql NOT LIKE 'CREATE VIRTUAL%'").fetchall():
        info = con.execute(f"PRAGMA table_xinfo({q(name)})").fetchall()
        cols = [(c[1], c[6]) for c in info if c[6] in (0, 2, 3)]
        wr = "WITHOUT ROWID" in con.execute("SELECT sql FROM sqlite_schema WHERE name=?", (name,)).fetchone()[0].upper()
        sel = []
        for cn, hidden in cols:
            sel.append("NULL" if hidden == 2 else q(cn))
        has_rowid = not wr
        rid = ", _rowid_" if has_rowid else ""
        # virtual generated columns come back NULL
        order = " ORDER BY _rowid_" if has_rowid else ""
        try:
            rows = con.execute(f"SELECT {', '.join(sel)}{rid} FROM {q(name)}{order}").fetchall()
        except sqlite3.Error as e:
            exp["tables"][name] = {"error": str(e)}
            continue
        exp["tables"][name] = {
            "columns": [c[0] for c in cols],
            "rowid": has_rowid,
            "rows": [[tagged(v) for v in row] for row in rows],
        }
    exp["indexes"] = {}
    for (name, tbl) in con.execute("SELECT name, tbl_name FROM sqlite_schema WHERE type='index'").fetchall():
        exp["indexes"][name] = tbl
    if wal:
        shutil.copy(path, path + ".tmp")
        shutil.copy(path + "-wal", path + "-walcopy")
        con.close()
        os.replace(path + ".tmp", path)
        os.replace(path + "-walcopy", path + "-wal")
        for p in (path + "-shm",):
            if os.path.exists(p):
                os.remove(p)
    else:
        con.close()
    with open(os.path.join(out, f"{n:05d}.json"), "w") as f:
        json.dump(exp, f)
