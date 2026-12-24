# Writes the test files of this folder:  python3 gen.py
# (Pillow 13 with libjpeg-turbo). Pillow writes the progressive files. It
# cannot write a sequential JPEG with a scan for each component, so this script
# writes those itself, with random coefficients, and checks that libjpeg gives
# the same pixels for both files of a pair.
import os, random
from PIL import Image

class Bits:
    def __init__(s): s.out=bytearray(); s.acc=0; s.n=0
    def put(s,v,k):
        s.acc=(s.acc<<k)|v; s.n+=k
        while s.n>=8:
            c=(s.acc>>(s.n-8))&255; s.out.append(c)
            if c==255: s.out.append(0)
            s.n-=8
        s.acc&=(1<<s.n)-1
    def flush(s):
        if s.n: s.put((1<<(8-s.n))-1, 8-s.n)

AC=[0,0xf0]+[(r<<4)|z for r in range(16) for z in range(1,11)]
ACI={v:i for i,v in enumerate(AC)}
def cat(v):
    k=abs(v).bit_length()
    return k,(v if v>=0 else v-1)&((1<<k)-1)
def block(b,coef,pred):
    d=coef[0]-pred; k,v=cat(d); b.put(k,4); b.put(v,k)
    run=0
    for c in coef[1:]:
        if c==0: run+=1; continue
        while run>15: b.put(ACI[0xf0],8); run-=16
        k,v=cat(c); b.put(ACI[(run<<4)|k],8); b.put(v,k); run=0
    if run: b.put(ACI[0],8)
    return coef[0]
def seg(m,body): return bytes([0xff,m])+(len(body)+2).to_bytes(2,'big')+bytes(body)

def make(w,h,fac,ri,seed):
    r=random.Random(seed)
    hm=max(f[0] for f in fac); vm=max(f[1] for f in fac)
    mx=(w+8*hm-1)//(8*hm); my=(h+8*vm-1)//(8*vm)
    blocks=[]
    for hh,vv in fac:
        g=[]
        for y in range(my*vv):
            row=[]
            for x in range(mx*hh):
                c=[0]*64; c[0]=r.randrange(-40,40)
                for _ in range(3): c[r.randrange(1,12)]=r.randrange(-6,7)
                if r.random()<0.1: c[63]=1
                row.append(c)
            g.append(row)
        blocks.append(g)
    head=b'\xff\xd8'+seg(0xdb,[0]+[8]*64)
    head+=seg(0xc0,[8,h>>8,h&255,w>>8,w&255,len(fac)]+sum(([i+1,(f[0]<<4)|f[1],0] for i,f in enumerate(fac)),[]))
    head+=seg(0xc4,[0]+[0,0,0,12]+[0]*12+list(range(12)))
    head+=seg(0xc4,[0x10]+[0]*7+[len(AC)]+[0]*8+AC)
    # one scan per component
    a=bytearray(head)
    if ri: a+=seg(0xdd,[ri>>8,ri&255])
    for i,(hh,vv) in enumerate(fac):
        bw=((w*hh+hm-1)//hm+7)//8; bh=((h*vv+vm-1)//vm+7)//8
        a+=seg(0xda,[1,i+1,0,0,63,0])
        b=Bits(); pred=0; rst=0
        for u in range(bw*bh):
            if ri and u and u%ri==0:
                b.flush(); b.out+=bytes([0xff,0xd0+rst]); rst=(rst+1)%8; pred=0
            pred=block(b,blocks[i][u//bw][u%bw],pred)
        b.flush(); a+=b.out
    a+=b'\xff\xd9'
    c=bytearray(head)
    c+=seg(0xda,[len(fac)]+sum(([i+1,0] for i in range(len(fac))),[])+[0,63,0])
    b=Bits(); pred=[0]*len(fac)
    for m in range(mx*my):
        for i,(hh,vv) in enumerate(fac):
            for j in range(hh*vv):
                pred[i]=block(b,blocks[i][vv*(m//mx)+j//hh][hh*(m%mx)+j%hh],pred[i])
    b.flush(); c+=b.out+b'\xff\xd9'
    return bytes(a),bytes(c)

out=os.path.dirname(os.path.abspath(__file__))
def same(a, b):
    assert Image.open(a).tobytes() == Image.open(b).tobytes(), b

# A smooth picture with some noise.
r=random.Random(144)
w,h=37,29
im=Image.new("RGB",(w,h))
im.putdata([tuple(min(255,max(0,c+r.randrange(-30,30))) for c in ((x*9+y*3)%256,(x*2+y*11)%256,(255-x*5)%256)) for y in range(h) for x in range(w)])
for name,sub,restart in (("prog420",2,{"restart_marker_blocks":3}),("prog422",1,{"restart_marker_rows":1})):
    a,b=f"{out}/{name}.jpg",f"{out}/{name}_restart.jpg"
    im.save(a,quality=60,subsampling=sub,progressive=True)
    im.save(b,quality=60,subsampling=sub,progressive=True,**restart)
    same(a,b)

# A scan for each component: with restart markers, and with a component
# sampled 2 where another is sampled 4.
for name,suffix,w,h,fac,ri,seed in (("seq420","restart",37,29,[(2,2),(1,1),(1,1)],3,144),("seq421","scans",16,16,[(4,1),(2,1),(2,1)],0,3)):
    scans,one=make(w,h,fac,ri,seed)
    a,b=f"{out}/{name}.jpg",f"{out}/{name}_{suffix}.jpg"
    open(a,"wb").write(one); open(b,"wb").write(scans)
    same(a,b)
