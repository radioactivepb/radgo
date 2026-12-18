import random, subprocess, sys, os
seed = int(sys.argv[1]); N = int(sys.argv[2])
rnd = random.Random(seed)
D = '/root/work/fmt/corp/med/'
man = open(D + 'manifest.tsv', 'a')
for i in range(N):
    name = f'{seed}_{i:04d}'
    cont = rnd.choice(['mp4', 'mp4', 'mov', 'mkv', 'mkv', 'webm', 'ogg', 'ogg', 'm4a', 'mka', 'opus', 'oga'])
    dur = rnd.choice([0.2, 0.5, 1, 2.5, 6])
    w, h = rnd.choice([(64, 48), (128, 72), (176, 144), (33*2, 17*2)])
    fps = rnd.choice([5, 24, 25, 30, '30000/1001', 60])
    sr = rnd.choice([8000, 16000, 22050, 44100, 48000]); ch = rnd.choice([1, 2, 2, 6])
    vcs = {'mp4': ['libx264', 'libx265', 'libaom-av1', 'libvpx-vp9', 'mpeg4'], 'mov': ['libx264', 'mjpeg', 'prores'], 'mkv': ['libx264', 'libvpx', 'libvpx-vp9', 'libaom-av1', 'libtheora', 'ffv1', 'mpeg4'], 'webm': ['libvpx', 'libvpx-vp9', 'libaom-av1'], 'ogg': ['libtheora', 'libvpx']}
    acs = {'mp4': ['aac', 'libopus', 'flac', 'ac3', 'libmp3lame', 'alac'], 'mov': ['aac', 'pcm_s16le', 'pcm_s24be', 'pcm_f32le', 'alac'], 'mkv': ['aac', 'libopus', 'libvorbis', 'flac', 'pcm_s16le', 'ac3', 'libmp3lame'], 'webm': ['libopus', 'libvorbis'], 'ogg': ['libvorbis', 'libopus', 'flac'], 'm4a': ['aac', 'alac', 'libopus', 'flac'], 'mka': ['libopus', 'libvorbis', 'flac', 'aac'], 'opus': ['libopus'], 'oga': ['libvorbis', 'flac', 'libopus']}
    cmd = ['ffmpeg', '-hide_banner', '-loglevel', 'error', '-y']
    nv = 0 if cont in ('m4a', 'mka', 'opus', 'oga') else rnd.choice([1, 1, 1, 0, 2])
    na = rnd.choice([1, 1, 0, 2]) if nv else rnd.choice([1, 1, 2] if cont not in ('opus',) else [1])
    if cont == 'ogg' and nv and rnd.random() < .5: pass
    if nv == 0 and na == 0: na = 1
    for k in range(nv): cmd += ['-f', 'lavfi', '-t', str(dur), '-i', f'testsrc2=s={w}x{h}:r={fps}']
    for k in range(na): cmd += ['-f', 'lavfi', '-t', str(dur * rnd.choice([1, 1, 0.7, 1.3])), '-i', f'sine=f={rnd.choice([220,440,1000])}:r={sr}' ]
    for k in range(nv + na): cmd += ['-map', str(k)]
    desc = []
    for k in range(nv):
        vc = rnd.choice(vcs.get(cont, ['libx264']))
        cmd += [f'-c:v:{k}', vc]; desc.append(vc)
        if vc in ('libx264', 'libx265', 'mpeg4'):
            bf = rnd.choice([0, 0, 2, 3]); cmd += [f'-bf:v:{k}', str(bf), f'-g:v:{k}', str(rnd.choice([1, 5, 12, 250]))]; desc.append(f'bf{bf}')
        if vc in ('libaom-av1',): cmd += ['-cpu-used', '8']
        if vc == 'libx264': cmd += ['-preset', 'ultrafast', '-pix_fmt', 'yuv420p']
        if vc == 'libx265': cmd += ['-preset', 'ultrafast', '-x265-params', 'log-level=error']
        if vc in ('libvpx', 'libvpx-vp9'): cmd += ['-deadline', 'realtime', '-cpu-used', '8']
        if vc == 'mjpeg': cmd += ['-pix_fmt', 'yuvj420p']
    for k in range(na):
        ac = rnd.choice(acs[cont]); c2 = ch
        if ac in ('libmp3lame',) and ch > 2: c2 = 2
        if ac == 'libopus' and sr not in (8000, 16000, 48000): cmd += [f'-ar:a:{k}', '48000']
        if ac == 'ac3' and sr < 32000: cmd += [f'-ar:a:{k}', '48000']
        if ac == 'libmp3lame' and sr == 8000 and cont == 'mp4': cmd += [f'-ar:a:{k}', '44100']
        cmd += [f'-c:a:{k}', ac, f'-ac:a:{k}', str(c2)]; desc.append(ac)
        if ac == 'libopus' and c2 == 6: cmd += [f'-mapping_family:a:{k}', '1']
    cmd += ['-strict', '-2']
    if cont in ('mp4', 'mov', 'm4a'):
        mf = rnd.choice(['', '', 'faststart', 'frag_keyframe+empty_moov', 'frag_keyframe+empty_moov+default_base_moof', 'dash+frag_keyframe', 'frag_every_frame+empty_moov', 'negative_cts_offsets', 'frag_keyframe+separate_moof+empty_moov', 'frag_custom+empty_moov+omit_tfhd_offset', 'cmaf+frag_keyframe', 'isml+frag_keyframe', 'frag_keyframe+global_sidx', 'delay_moov+frag_keyframe'])
        if mf: cmd += ['-movflags', mf]; desc.append(mf)
        if rnd.random() < .2: cmd += ['-frag_duration', str(rnd.choice([100000, 500000]))]
        if rnd.random() < .15: cmd += ['-use_editlist', rnd.choice(['0', '1'])]
        if rnd.random() < .1: cmd += ['-min_frag_duration', '200000']
        if rnd.random() < .15: cmd += ['-metadata:s:v:0', 'rotate=90'] if nv else []
        if rnd.random() < .15: cmd += ['-video_track_timescale', str(rnd.choice([600, 90000, 30000]))]
        if rnd.random() < .1: cmd += ['-write_tmcd', '0']
    if cont in ('mkv', 'webm', 'mka'):
        if rnd.random() < .3: cmd += ['-cluster_size_limit', str(rnd.choice([1024, 20000]))]
        if rnd.random() < .3: cmd += ['-cluster_time_limit', str(rnd.choice([40, 500]))]
        if rnd.random() < .2: cmd += ['-live', '1']
        if rnd.random() < .2: cmd += ['-reserve_index_space', '2000']
        if rnd.random() < .2: cmd += ['-cues_to_front', '1']
        if rnd.random() < .15: cmd += ['-write_crc32', '1']
        if rnd.random() < .15 and cont == 'webm': cmd += ['-dash', '1']
        if rnd.random() < .2: cmd += ['-default_mode', rnd.choice(['infer', 'passthrough'])]
        if rnd.random() < .2: cmd += ['-metadata', 'title=héllo wörld', '-metadata:s:0', 'language=fra']
    if cont in ('ogg', 'oga', 'opus'):
        if rnd.random() < .4: cmd += ['-page_duration', str(rnd.choice([1, 20000, 5000000]))]
        if rnd.random() < .2: cmd += ['-serial_offset', str(rnd.randrange(1 << 20))]
    fmtname = {'mkv': 'matroska', 'mka': 'matroska', 'm4a': 'ipod' if rnd.random() < .5 else 'mp4', 'oga': 'ogg', 'opus': 'opus'}.get(cont, cont)
    if cont in ('opus', 'oga', 'ogg'): fmtname = 'ogg'
    out = D + name + '.' + cont
    p = subprocess.run(cmd + ['-f', fmtname, out], capture_output=True, timeout=200)
    if p.returncode != 0 or not os.path.exists(out) or os.path.getsize(out) == 0:
        print('genfail', cont, desc, p.stderr.decode()[-160:].replace('\n', ' '))
        if os.path.exists(out): os.remove(out)
        continue
    man.write(f'{name}.{cont}\t{" ".join(desc)}\n')
