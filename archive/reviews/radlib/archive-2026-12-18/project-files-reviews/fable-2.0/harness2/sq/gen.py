import sqlite3, random, json, os, sys, shutil, struct
out = sys.argv[1]; n0=int(sys.argv[2]); n1=int(sys.argv[3])
TYPES = ["INTEGER","INT","TEXT","BLOB","REAL","NUMERIC","","VARCHAR(10)","DOUBLE PRECISION","DECIMAL(10,5)","BOOLEAN","DATE","FLOATING POINT","CHARINT","BIGINT UNSIGNED","NCHAR(55)","CLOB","FLOAT","STRING","BLOB_TEXT","INTEGER NOT","REALTEXT","POINT"]
STRICT_TYPES = ["INTEGER","INT","TEXT","BLOB","REAL","ANY"]
def ident(r,i):
    base = r.choice(["c%d","Col%d","x y%d","sel\"ect%d","é%d","a]b%d","k`q%d","check%d","primary%d","as%d"])%i
    return base
def q(r,name):
    k = r.randrange(4)
    if all(ch.isalnum() and ord(ch)<128 for ch in name) and not name[0].isdigit() and name.rstrip('0123456789').lower() not in("check","primary","as") and k==0: return name
    if k==1 and ']' not in name: return '['+name+']'
    if k==2: return '`'+name.replace('`','``')+'`'
    return '"'+name.replace('"','""')+'"'
def val(r, strict_t=None):
    k = r.randrange(12)
    if strict_t in("INTEGER","INT"): k = r.choice([0,1,2,3])
    elif strict_t=="TEXT": k=r.choice([0,6,7,8])
    elif strict_t=="BLOB": k=r.choice([0,9])
    elif strict_t=="REAL": k=r.choice([0,4,5,1])
    if k==0: return None
    if k==1: return r.choice([0,1,-1,127,128,-128,-129,32767,32768,-32769,8388607,8388608,2**31-1,2**31,-2**31-1,2**47-1,2**47,-2**47-1,2**63-1,-2**63])
    if k==2: return r.randrange(-1000,1000)
    if k==3: return r.randrange(-2**63,2**63)
    if k==4: return r.choice([0.0,-0.0,1.5,1e300,-1e-300,3.0,2.0**53,float(r.randrange(-100,100)),1e15,9007199254740993.0, 1e19, -9.3e18, float('inf')])
    if k==5: return r.random()*10**r.randrange(-5,20)
    if k==6: return r.choice(["","a","héllo","日本語","😀x","123","1.5","-7","1e3"," 12 ","0x10","12abc","+5",".5","5.","1e","Inf","nan", "9223372036854775808","1.0","007", "3.0e0"])
    if k==7: return "".join(r.choice("abc é😀\n\0'\"") for _ in range(r.randrange(0,40)))
    if k==8: return r.choice(["x","yz","long"])*r.choice([1,10,300,2000,20000])
    if k==9: return bytes(r.randrange(256) for _ in range(r.choice([0,1,5,50,500,5000,70000])))
    if k==10: return r.choice([True,False]) and 1 or 0
    return r.randrange(0,5)
def enc(v):
    if v is None: return None
    if isinstance(v,int): return ["i",str(v)]
    if isinstance(v,float): return ["f",struct.pack(">d",v).hex()]
    if isinstance(v,str): return ["s",v.encode("utf-8","surrogatepass").hex()]
    return ["b",bytes(v).hex()]
def lit(r):
    return r.choice(["NULL","5","-5","+5","1.5","-1.5e3","'it''s'","'x'","X'0aFF'","TRUE","FALSE","(7)","(-7)","('p')","0x1F","''","9223372036854775807","-9223372036854775808","1e999","(1+2)","CURRENT_TIMESTAMP","\"dq\"","(NULL)","1_000" if sqlite3.sqlite_version_info>=(3,46) else "3","abs(-3)" if False else "(abs(-3))", ".5","5.","-.5e1","'a' 'b'" if False else "'ab'"])
for seed in range(n0,n1):
    r = random.Random(seed)
    path = os.path.join(out,"c%05d.db"%seed)
    for s in ("","-wal","-shm"):
        try: os.remove(path+s)
        except FileNotFoundError: pass
    con = sqlite3.connect(path, isolation_level=None)
    con.text_factory = bytes
    c = con.cursor()
    c.execute("PRAGMA page_size=%d"%r.choice([512,1024,4096,4096,8192,65536]))
    c.execute("PRAGMA encoding='%s'"%r.choice(["UTF-8","UTF-8","UTF-16le","UTF-16be"]))
    c.execute("PRAGMA auto_vacuum=%d"%r.choice([0,0,1,2]))
    wal = r.random()<0.3
    if wal: c.execute("PRAGMA journal_mode=WAL"); c.execute("PRAGMA wal_autocheckpoint=%d"%r.choice([0,5,1000]))
    tables=[]
    for ti in range(r.randrange(1,4)):
        tn = r.choice(["t%d","T b%d","sq\"l%d","tàb%d"])%ti
        strict = r.random()<0.15
        worowid = r.random()<0.2
        ncol = r.randrange(1,7)
        cols=[]; defs=[]
        pkdone=False
        for ci in range(ncol):
            name = ident(r,ci)
            t = r.choice(STRICT_TYPES if strict else TYPES)
            d = q(r,name)+" "+t
            gen=""
            if ci>0 and r.random()<0.1 and not strict:
                gen = r.choice(["stored","virtual"])
                d = q(r,name)+" "+r.choice(["INT","TEXT",""])+" "+r.choice(["GENERATED ALWAYS AS","AS"])+" ("+q(r,cols[0][0])+r.choice([""," || 'x, y)'"," + 1"])+") "+gen.upper()
            else:
                extras=[]
                if not pkdone and r.random()<0.3:
                    pkdone=True
                    extras.append("PRIMARY KEY"+r.choice([""," ASC"," DESC"])+(" AUTOINCREMENT" if t=="INTEGER" and not worowid and r.random()<0.3 else ""))
                    if worowid: extras.append("NOT NULL")
                if r.random()<0.2: extras.append("NOT NULL DEFAULT 3" if not strict or t in("INTEGER","INT","ANY","REAL") else "NOT NULL DEFAULT 'q'" if t=="TEXT" else "")
                elif r.random()<0.2 and not strict: extras.append("DEFAULT "+lit(r))
                if r.random()<0.15: extras.append("CHECK ("+q(r,name)+" IS NULL OR "+q(r,name)+" != 'a,b)')")
                if r.random()<0.1: extras.append("COLLATE NOCASE")
                if r.random()<0.1: extras.append("/* c, ) */")
                if r.random()<0.1: extras.append("CONSTRAINT cn UNIQUE")
                r.shuffle(extras)
                d += " "+" ".join(extras)
            cols.append((name,t,gen)); defs.append(d)
        nongens=[cn for cn,_,g in cols if not g]
        if not pkdone and (worowid or r.random()<0.2):
            k = r.sample(nongens, min(len(nongens), r.randrange(1,3)))
            defs.append("PRIMARY KEY ("+", ".join(q(r,x)+r.choice([""," DESC"]) for x in k)+")")
            pkdone=True
        if r.random()<0.15: defs.append("CHECK (1 /* , */ )")
        if r.random()<0.15: defs.append("UNIQUE ("+q(r,nongens[0])+")")
        opts=[]
        if worowid and pkdone: opts.append("WITHOUT ROWID")
        if strict: opts.append("STRICT")
        sql = "CREATE TABLE "+q(r,tn)+r.choice([" (","(\n  ","( -- hi\n"])+r.choice([", ",",\n\t"]).join(defs)+")"+(" "+", ".join(opts) if opts else "")
        try: c.execute(sql)
        except sqlite3.Error as e:
            continue
        tables.append([tn,cols,strict])
        if r.random()<0.4:
            try: c.execute("CREATE "+r.choice(["","UNIQUE "])+"INDEX "+q(r,"ix%d"%ti)+" ON "+q(r,tn)+"("+q(r,nongens[0])+r.choice([""," DESC"," COLLATE NOCASE"])+")"+r.choice([""," WHERE "+q(r,nongens[0])+" IS NOT NULL"]))
            except sqlite3.Error: pass
    def ins(tn,cols,strict,k):
        nong=[(cn,t) for cn,t,g in cols if not g]
        for _ in range(k):
            use = [x for x in nong if r.random()<0.85]
            if not use: use=nong[:1]
            try:
                c.execute("INSERT OR IGNORE INTO "+q(r,tn)+"("+",".join(q(r,x[0]) for x in use)+") VALUES ("+",".join("?"*len(use))+")",[val(r, x[1] if strict else None) for x in use])
            except (sqlite3.Error,OverflowError) as e: pass
    for step in range(r.randrange(1,8)):
        if not tables: break
        t = r.choice(tables); tn,cols,strict=t
        k = r.randrange(6)
        c.execute("BEGIN")
        try:
            if k<=2: ins(tn,cols,strict,r.choice([1,5,40,300]))
            elif k==3:
                c.execute("DELETE FROM "+q(r,tn)+" WHERE abs(random())%3=0")
            elif k==4:
                name="add%d"%step; ty=r.choice(TYPES if not strict else STRICT_TYPES)
                d = "ALTER TABLE "+q(r,tn)+" ADD COLUMN "+q(r,name)+" "+ty+r.choice([""," DEFAULT "+lit(r)," NOT NULL DEFAULT "+r.choice(["5","'z'","1.25","X'00'"]), " AS (1) VIRTUAL" if not strict else ""])
                try:
                    c.execute(d); cols.append((name,ty,"virtual" if "VIRTUAL" in d else ""))
                except sqlite3.Error: pass
            elif k==5:
                j = r.randrange(len(cols))
                if r.random()<0.5:
                    nn = "rn%d"%step
                    try:
                        c.execute("ALTER TABLE "+q(r,tn)+" RENAME COLUMN "+q(r,cols[j][0])+" TO "+q(r,nn)); cols[j]=(nn,cols[j][1],cols[j][2])
                    except sqlite3.Error: pass
                else:
                    try:
                        c.execute("ALTER TABLE "+q(r,tn)+" DROP COLUMN "+q(r,cols[j][0])); del cols[j]
                    except sqlite3.Error: pass
        finally:
            try: c.execute("COMMIT")
            except sqlite3.Error: pass
        if r.random()<0.1:
            try: c.execute("VACUUM")
            except sqlite3.Error: pass
    exp={"tables":{}}
    for (tn,) in c.execute("SELECT name FROM sqlite_schema WHERE type='table'").fetchall():
        tn=tn.decode()
        info = c.execute("PRAGMA table_xinfo("+'"'+tn.replace('"','""')+'"'+")").fetchall()
        worow = False
        try:
            rows = c.execute('SELECT rowid, * FROM "'+tn.replace('"','""')+'" ORDER BY rowid').fetchall()
        except sqlite3.Error:
            worow=True
            rows = [(0,)+x for x in c.execute('SELECT * FROM "'+tn.replace('"','""')+'"').fetchall()]
        vis=[x for x in info if x[6] in (0,2,3)]
        def e2(v):
            if isinstance(v,bytes): return None
        # need types: use typeof
        sel = ",".join('typeof("%s")'%x[1].decode().replace('"','""') for x in vis)
        if worow: trows = c.execute('SELECT '+sel+' FROM "'+tn.replace('"','""')+'"').fetchall()
        else: trows = c.execute('SELECT '+sel+' FROM "'+tn.replace('"','""')+'" ORDER BY rowid').fetchall()
        orow=[]
        for rw,tr in zip(rows,trows):
            vals=[]
            for v,ty in zip(rw[1:],tr):
                ty=ty.decode()
                if v is None: vals.append(None)
                elif ty=="integer": vals.append(["i",str(v)])
                elif ty=="real": vals.append(["f",struct.pack(">d",v).hex()])
                elif ty=="text": vals.append(["s",v.hex()])
                else: vals.append(["b",v.hex()])
            orow.append([str(rw[0]),vals])
        exp["tables"][tn]={"worowid":worow,"cols":[[x[1].decode(),x[2].decode(),x[3],x[5],x[6]] for x in vis],"rows":orow}
    exp["enc"]=c.execute("PRAGMA encoding").fetchone()[0].decode()
    json.dump(exp,open(path+".json","w"))
    # snapshot with wal: copy while open
    snap = os.path.join(out,"s%05d.db"%seed)
    shutil.copyfile(path,snap)
    if os.path.exists(path+"-wal") and os.path.getsize(path+"-wal")>0: shutil.copyfile(path+"-wal",snap+"-wal")
    elif os.path.exists(snap+"-wal"): os.remove(snap+"-wal")
    os.rename(path+".json",snap+".json")
    con.close()
    for s in ("","-wal","-shm"):
        try: os.remove(path+s)
        except FileNotFoundError: pass
