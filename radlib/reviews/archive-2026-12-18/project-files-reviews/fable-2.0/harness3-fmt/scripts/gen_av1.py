import random, subprocess, sys, os
seed = int(sys.argv[1]); N = int(sys.argv[2])
rnd = random.Random(seed)
D = '/root/work/fmt/corp/av1/'
def run(cmd, t=240):
    try:
        p = subprocess.run(cmd, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE, timeout=t)
        return p.returncode, p.stderr.decode('utf8', 'replace')[-400:]
    except subprocess.TimeoutExpired:
        return -9, 'timeout'
log = open(D + 'gen.log', 'a')
for i in range(N):
    name = f'{seed}_{i:04d}'
    w = rnd.choice([16, 17, 33, 64, 65, 96, 127, 128, 130, 176, 200, 255, 256, 320, 352, 513])
    h = rnd.choice([16, 18, 31, 64, 66, 72, 97, 128, 144, 150, 240, 288, 257])
    nf = rnd.choice([1, 2, 3, 5, 8, 12, 20, 33])
    src = rnd.choice(['testsrc2', 'mandelbrot', 'smptebars', 'rgbtestsrc', 'life', 'cellauto', 'noise', 'gradients', 'screen'])
    if src == 'noise':
        inp = f'testsrc2=s={w}x{h}:r=25,noise=alls={rnd.randint(5,60)}:allf=t+u'
    elif src == 'life':
        inp = f'life=s={w}x{h}:r=25:mold=10:ratio=0.2:death_color=#102030:life_color=#f0e040'
    elif src == 'cellauto':
        inp = f'cellauto=s={w}x{h}:r=25'
    elif src == 'screen':
        inp = f'testsrc=s={w}x{h}:r=25,drawgrid=w=16:h=16:c=red,drawbox=x=3:y=3:w=20:h=10:c=blue:t=fill'
    else:
        inp = f'{src}=s={w}x{h}:r=25'
    if rnd.random() < .3:
        inp += f',scroll=h={rnd.choice([0.01,0.05,-0.03])}:v={rnd.choice([0,0.02,-0.04])}'
    if rnd.random() < .2:
        inp += f',rotate=a=t*{rnd.choice([0.3,1,3])}'
    if rnd.random() < .15:
        inp += ',zoompan=z=1+on/40:d=1:s=%dx%d' % (w, h)
    enc = rnd.choice(['aom'] * 6 + ['svt'] * 2 + ['rav1e'])
    pix = rnd.choice(['yuv420p'] * 4 + ['yuv420p10le'] * 2 + ['yuv444p', 'yuv422p', 'yuv444p10le', 'yuv422p10le', 'yuv420p12le', 'yuv444p12le', 'yuv422p12le', 'gray', 'gray10le', 'gray12le', 'gbrp'])
    cmd = ['ffmpeg', '-hide_banner', '-loglevel', 'error', '-y', '-f', 'lavfi', '-i', inp, '-frames:v', str(nf)]
    desc = ''
    if enc == 'aom':
        p = {}
        usage = rnd.choice(['good', 'good', 'realtime', 'allintra'])
        p['cpu-used'] = rnd.randint(2, 9) if usage != 'realtime' else rnd.randint(5, 10)
        def maybe(k, vals, pr=.3):
            if rnd.random() < pr: p[k] = rnd.choice(vals)
        maybe('tile-columns', [0, 1, 2, 3]); maybe('tile-rows', [0, 1, 2])
        
        maybe('tune-content', ['screen', 'film'], .25)
        maybe('enable-palette', [0, 1], .2); maybe('enable-intrabc', [0, 1], .2)
        maybe('error-resilient', [1], .1); 
        maybe('auto-alt-ref', [0, 1], .2)
        maybe('enable-cdef', [0, 1], .2); maybe('enable-restoration', [0, 1], .3); maybe('enable-obmc', [0, 1], .2)
        maybe('enable-warped-motion', [0, 1], .2); maybe('enable-global-motion', [0, 1], .2)
        maybe('film-grain-test', list(range(1, 17)), .15); maybe('denoise-noise-level', [5, 20, 50], .07)
        maybe('enable-tx64', [0, 1], .1); maybe('enable-rect-partitions', [0], .1); maybe('enable-ab-partitions', [0], .05)
        maybe('enable-1to4-partitions', [0], .05); maybe('sb-size', ['64', '128', 'dynamic'], .4)
        maybe('lossless', [1], .08); maybe('deltaq-mode', [0, 1, 2, 3], .25); maybe('aq-mode', [0, 1, 2, 3], .3)
        maybe('enable-dual-filter', [0], .1); maybe('enable-interintra-comp', [0, 1], .1); maybe('enable-masked-comp', [0, 1], .1)
        maybe('enable-onesided-comp', [0], .1); maybe('enable-ref-frame-mvs', [0], .1); maybe('enable-order-hint', [0], .06)
        maybe('enable-dist-wtd-comp', [0], .1); maybe('enable-diff-wtd-comp', [0], .1); maybe('enable-interintra-wedge', [0], .1)
        maybe('enable-smooth-interintra', [0], .1); maybe('enable-cfl-intra', [0], .1); maybe('enable-filter-intra', [0], .1)
        maybe('enable-intra-edge-filter', [0], .1); maybe('enable-angle-delta', [0], .05); maybe('enable-paeth-intra', [0], .05)
        maybe('enable-smooth-intra', [0], .05); maybe('reduced-tx-type-set', [1], .1); maybe('use-intra-dct-only', [1], .05)
        maybe('use-inter-dct-only', [1], .05); maybe('enable-flip-idtx', [0], .05); maybe('enable-chroma-deltaq', [1], .15)
        maybe('tile-width', ['1', '2,1'], .05); maybe('frame-parallel', [1], .05)
        maybe('mode-cost-upd-freq', [1, 2], .05); maybe('disable-cdf-update' if False else 'cdf-update-mode', [0, 1, 2], .15)
        maybe('enable-switchable-motion-mode' if False else 'enable-overlay', [0, 1], .05)
        maybe('enable-tpl-model', [0], .1); maybe('enable-keyframe-filtering', [0, 1, 2], .1); maybe('still-picture', [1], .0)
        maybe('reduced-still-picture-hdr' if False else 'enable-qm', [1], .25)
        if p.get('enable-qm'): p['qm-min'] = rnd.randint(0, 8); p['qm-max'] = rnd.randint(p['qm-min'], 15)
        maybe('delta-lf-mode', [1], .15); maybe('color-range' if False else 'chroma-sample-position', [0, 1, 2], .05)
        maybe('sharpness', [1, 4, 7], .1); maybe('loopfilter-control', [0, 1, 2, 3], .1)
        maybe('max-reference-frames', [3, 4, 7], .1); maybe('reduced-reference-set', [1], .05)
        crf = rnd.choice([0, 5, 20, 35, 50, 63]) if 'lossless' not in p else 0
        cmd += ['-c:v', 'libaom-av1', '-pix_fmt', pix, '-usage', usage, '-crf', str(crf), '-b:v', '0', '-strict', 'experimental',
                '-aom-params', ':'.join(f'{k}={v}' for k, v in p.items())]
        if nf == 1 and rnd.random() < .5: cmd += ['-still-picture', '1']
        if rnd.random() < .25: cmd += ['-g', str(rnd.choice([1, 3, 7]))]
        if rnd.random() < .4: cmd += ['-lag-in-frames', str(rnd.choice([0, 3, 8, 19]))]
        desc = f'aom {usage} crf{crf} {p}'
    elif enc == 'svt':
        if pix not in ('yuv420p', 'yuv420p10le'): pix = rnd.choice(['yuv420p', 'yuv420p10le'])
        if w < 64 or h < 64: w = max(w, 64); h = max(h, 64); cmd[cmd.index('-i') + 1] = f'testsrc2=s={w}x{h}:r=25'
        sp = {'preset': rnd.randint(4, 12), 'crf': rnd.choice([1, 10, 30, 50, 63])}
        def maybe(k, vals, pr=.3):
            if rnd.random() < pr: sp[k] = rnd.choice(vals)
        maybe('scm', [0, 1, 2]); maybe('film-grain', [5, 20, 50], .25); maybe('tile-columns', [1, 2]); maybe('tile-rows', [1, 2])
        maybe('superres-mode', [1, 2], .2)
        if 'superres-mode' in sp: sp['superres-denom'] = rnd.randint(9, 16); sp['superres-kf-denom'] = rnd.randint(9, 16)
        maybe('resize-mode', [1, 2], .15)
        if 'resize-mode' in sp: sp['resize-denom'] = rnd.randint(9, 16); sp['resize-kf-denom'] = rnd.randint(9, 16)
        maybe('enable-overlays', [1], .1); maybe('enable-tf', [0], .2); maybe('pred-struct', [1, 2], .3); maybe('keyint', [1, 5, -1], .3)
        maybe('enable-qm', [1], .3); maybe('aq-mode', [0, 1, 2], .3); maybe('enable-restoration', [0, 1], .2); maybe('enable-cdef', [0], .1)
        maybe('enable-dlf', [0, 1], .1); maybe('fast-decode', [1], .1); maybe('lossless', [1], .05); maybe('avif', [1], .0)
        maybe('hierarchical-levels', [1, 2, 3, 4, 5], .2); maybe('sframe-dist', [3], .05); maybe('irefresh-type', [1, 2], .2)
        cmd += ['-c:v', 'libsvtav1', '-pix_fmt', pix, '-svtav1-params', ':'.join(f'{k}={v}' for k, v in sp.items())]
        desc = f'svt {sp}'
    else:
        if pix.startswith('g'): pix = 'yuv420p'
        if w < 64 or h < 64: w = max(w, 64); h = max(h, 64); cmd[cmd.index('-i') + 1] = f'testsrc2=s={w}x{h}:r=25'
        rp = {'speed': rnd.randint(3, 10), 'quantizer': rnd.choice([0, 30, 100, 200, 255])}
        if rnd.random() < .3: rp['tile_cols'] = rnd.choice([2, 4])
        if rnd.random() < .3: rp['tile_rows'] = rnd.choice([2])
        if rnd.random() < .3: rp['low_latency'] = 'true'
        if rnd.random() < .2: rp['film_grain'] = rnd.choice([10, 30])
        if rnd.random() < .2: rp['still_picture'] = 'true'; cmd[cmd.index('-frames:v') + 1] = '1'
        if rnd.random() < .2: rp['switch_frame_interval'] = 3
        if rnd.random() < .2: rp['error_resilient'] = 'true'
        if rnd.random() < .2: rp['tune'] = 'Psnr'
        cmd += ['-c:v', 'librav1e', '-pix_fmt', pix, '-rav1e-params', ':'.join(f'{k}={v}' for k, v in rp.items())]
        desc = f'rav1e {rp}'
    obu = D + name + '.obu'
    rc, err = run(cmd + ['-f', 'obu', obu])
    if rc != 0 or not os.path.exists(obu) or os.path.getsize(obu) == 0:
        log.write(f'{name} ENCFAIL {w}x{h} {pix} nf{nf} {desc} :: {err.strip()[-150:]}\n')
        if os.path.exists(obu): os.remove(obu)
        continue
    dec = rnd.choice(['libdav1d', 'libaom-av1'])
    rc, err = run(['ffmpeg', '-hide_banner', '-loglevel', 'error', '-y', '-c:v', 'libdav1d', '-i', obu, '-fps_mode', 'passthrough', '-f', 'rawvideo', D + name + '.yuv'])
    if rc != 0:
        log.write(f'{name} DECFAIL {desc} :: {err.strip()[-150:]}\n'); os.remove(obu); continue
    log.write(f'{name} OK {w}x{h} {pix} nf{nf} src={src} {desc}\n')
