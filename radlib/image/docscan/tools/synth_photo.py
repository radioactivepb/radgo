"""Make synthetic test photos and scans for image/docscan.

Takes a rendered print (a grayscale image of a drawing) and writes a
simulated phone photo (sheet tilted in 3D on a desk, uneven lighting and
a shadow) or a simulated flatbed scan (small rotation, blur, noise) as
JPEG and PDF, plus a JSON file with the true corners or angle.

Usage: synth_photo.py PRINT.png SEED OUT [photo|scan]

A tuning aid only (needs numpy, OpenCV and img2pdf); the Go package does
not use it.
"""
import cv2, numpy as np, img2pdf, sys, json
rng = np.random.default_rng(int(sys.argv[2]) if len(sys.argv)>2 else 1)
page = cv2.imread(sys.argv[1], cv2.IMREAD_GRAYSCALE)  # rendered print
out = sys.argv[3]
kind = sys.argv[4] if len(sys.argv)>4 else 'photo'
H, W = page.shape
# paper colour, slight toner variation
paper = page.astype(np.float32)/255.0
ink = 1-paper
img_ = 1 - ink*rng.uniform(0.75,0.95)
if kind == 'scan':
    ang = rng.uniform(-1.5,1.5)
    M = cv2.getRotationMatrix2D((W/2,H/2), ang, 1)
    res = cv2.warpAffine(img_, M, (W,H), borderValue=1.0)
    res = cv2.GaussianBlur(res,(0,0),0.7)
    res = res*rng.uniform(0.9,0.97) + rng.normal(0,0.02,res.shape)
    res = np.clip(res*255,0,255).astype(np.uint8)
    cv2.imwrite(out+'.jpg', res, [cv2.IMWRITE_JPEG_QUALITY, 80])
    json.dump({'angle':ang}, open(out+'.json','w'))
else:
    OW, OH = 4032, 3024
    # desk background: dark wood-ish texture
    bg = np.full((OH,OW,3), rng.uniform(60,110), np.float32)
    bg += cv2.GaussianBlur(rng.normal(0,25,(OH,OW,1)).astype(np.float32),(0,0),9)[:,:,None]
    bg *= np.array([0.8,0.95,1.15],np.float32)
    # true pinhole camera: sheet in 3D, tilted, seen by f ~ 0.8*width
    f = 0.8*OW
    aspect = W/H
    sw_ = 1.0; sh_ = 1.0/aspect
    pts3 = np.array([[-sw_/2,-sh_/2,0],[sw_/2,-sh_/2,0],[sw_/2,sh_/2,0],[-sw_/2,sh_/2,0]])
    ax, ay, az = np.deg2rad(rng.uniform(-22,22)), np.deg2rad(rng.uniform(-18,18)), np.deg2rad(rng.uniform(-6,6))
    Rx = np.array([[1,0,0],[0,np.cos(ax),-np.sin(ax)],[0,np.sin(ax),np.cos(ax)]])
    Ry = np.array([[np.cos(ay),0,np.sin(ay)],[0,1,0],[-np.sin(ay),0,np.cos(ay)]])
    Rz = np.array([[np.cos(az),-np.sin(az),0],[np.sin(az),np.cos(az),0],[0,0,1]])
    P = pts3 @ (Rz@Ry@Rx).T
    # distance so the sheet fills ~80% of the frame
    for dz in np.linspace(0.5,5,400):
        q = P + [rng.uniform(-0.02,0.02),0,dz] if False else P + [0,0,dz]
        u = f*q[:,0]/q[:,2]; v = f*q[:,1]/q[:,2]
        if (u.max()-u.min()) < 0.86*OW and (v.max()-v.min()) < 0.86*OH: break
    dst = np.float32(np.stack([u+OW/2+rng.uniform(-80,80), v+OH/2+rng.uniform(-60,60)],1))
    # pre-blur the source for antialiased downsampling
    sc = np.sqrt(abs(np.linalg.det(cv2.getPerspectiveTransform(np.float32([[0,0],[W,0],[W,H],[0,H]]),dst)[:2,:2])))
    if sc < 1: img_ = cv2.GaussianBlur(img_,(0,0),0.5/sc)
    M = cv2.getPerspectiveTransform(np.float32([[0,0],[W,0],[W,H],[0,H]]),dst)
    rot = az
    warped = cv2.warpPerspective(img_, M, (OW,OH), flags=cv2.INTER_LINEAR, borderValue=-1)
    mask = cv2.warpPerspective(np.ones_like(img_), M, (OW,OH), borderValue=0)
    paperRGB = np.stack([warped]*3,-1)*np.array([238,240,242],np.float32)
    out_ = bg*(1-mask[:,:,None]) + paperRGB*mask[:,:,None]
    # lighting: gradient + soft shadow blob
    yy,xx = np.mgrid[0:OH,0:OW].astype(np.float32)
    g = 1 - rng.uniform(0.15,0.35)*((xx/OW)*np.cos(rot*5)+(yy/OH)*0.5)
    sx, sy = rng.uniform(0,OW), rng.uniform(0,OH)
    shadow = 1 - rng.uniform(0.2,0.35)*np.exp(-(((xx-sx)/(OW*0.25))**2+((yy-sy)/(OH*0.3))**2))
    out_ *= (g*shadow)[:,:,None]
    out_ = cv2.GaussianBlur(out_,(0,0),rng.uniform(0.9,1.4))
    out_ += rng.normal(0,4,out_.shape)
    out_ = np.clip(out_,0,255).astype(np.uint8)
    cv2.imwrite(out+'.jpg', out_[:,:,::-1], [cv2.IMWRITE_JPEG_QUALITY, 85])
    json.dump({'corners':dst.tolist(),'aspect':W/H}, open(out+'.json','w'))
with open(out+'.pdf','wb') as f:
    f.write(img2pdf.convert(out+'.jpg'))
