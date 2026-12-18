import struct, sys, zlib, io, os
sys.path.insert(0,'/root/work/fmt/py/site')
import numpy as np
from PIL import Image
D='/root/work/fmt/corp/img/'
def chunk(t,d): return struct.pack('>I',len(d))+t+d+struct.pack('>I',zlib.crc32(t+d))
def ref(name):
    b=open(D+name,'rb').read(); p=8; pre=[]; frames=[]; cur=None; ihdr=None; seen_idat=False; default_hidden=True
    while p<len(b):
        n,t=struct.unpack('>I4s',b[p:p+8]); d=b[p+8:p+8+n]; p+=12+n
        if t==b'IHDR': ihdr=d
        elif t==b'fcTL':
            seq,w,h,x,y,dn,dd,disp,bl=struct.unpack('>IIIIIHHBB',d)
            cur=dict(w=w,h=h,x=x,y=y,disp=disp,bl=bl,data=[]); frames.append(cur)
        elif t==b'IDAT':
            if cur is not None and not any(True for f in frames[:-1]): cur['data'].append(d)
        elif t==b'fdAT': cur['data'].append(d[4:])
        elif t in (b'PLTE',b'tRNS',b'gAMA',b'sBIT'): pre.append((t,d))
    W,H=struct.unpack('>II',ihdr[:8])
    canvas=np.zeros((H,W,4)); outs=[]
    prev=None
    for i,f in enumerate(frames):
        if not f['data']: return None
        png=b'\x89PNG\r\n\x1a\n'+chunk(b'IHDR',struct.pack('>II',f['w'],f['h'])+ihdr[8:])+b''.join(chunk(t,d) for t,d in pre if t in(b'PLTE',b'tRNS'))+chunk(b'IDAT',b''.join(f['data']))+chunk(b'IEND',b'')
        src=np.array(Image.open(io.BytesIO(png)).convert('RGBA')).astype(float)
        disp=f['disp']
        if i==0 and disp==2: disp=1
        x,y,w,h=f['x'],f['y'],f['w'],f['h']
        saved=canvas.copy()
        reg=canvas[y:y+h,x:x+w]
        if f['bl']==0 or i==0 and False: reg[:]=src
        else:
            sa=src[...,3:4]/255; da=reg[...,3:4]/255
            oa=sa+da*(1-sa)
            with np.errstate(invalid='ignore',divide='ignore'):
                oc=np.where(oa>0,(src[...,:3]*sa+reg[...,:3]*da*(1-sa))/oa,0)
            reg[...,:3]=oc; reg[...,3:4]=oa*255
        outs.append(canvas.copy())
        if disp==1: canvas[y:y+h,x:x+w]=0
        elif disp==2: canvas=saved
    return W,H,outs
bad=0;n=0
for line in open(D+'manifest.tsv'):
    name,fmt,desc=line.rstrip('\n').split('\t')
    if fmt!='apng' or not os.path.exists(D+name+'.raw'): continue
    r=ref(name)
    if r is None: continue
    W,H,outs=r; n+=1
    mine=open(D+name+'.raw','rb').read(); nl=mine.index(b'\n'); q=nl+1
    hw=mine[:nl].split()
    if int(hw[2])!=len(outs): print('NF',name,hw,len(outs)); bad+=1; continue
    for k,o in enumerate(outs):
        q+=4; got=np.frombuffer(mine[q:q+W*H*4],dtype=np.uint8).reshape(H,W,4).astype(float); q+=W*H*4
        d=np.abs(got-o); d[(got[...,3]==0)&(o[...,3]<0.5)]=0
        # colour error matters less at low alpha
        d[...,:3]*= (np.minimum(got[...,3:4],o[...,3:4])/255)
        if d.max()>1.6: bad+=1; ys,xs=np.nonzero(d.max(-1)>1.6); print('DIFF',name,'frame',k,d.max(),got[ys[0],xs[0]],o[ys[0],xs[0]],desc[:160]); break
print(n,'apng',bad,'bad')
