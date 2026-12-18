import sys, os, subprocess, json, collections
D = '/root/work/fmt/corp/med/'
def probe(p):
    r = subprocess.run(['ffprobe', '-v', 'error', '-show_streams', '-show_packets', '-show_data_hash', 'CRC32', '-of', 'json', p], capture_output=True)
    j = json.loads(r.stdout or '{}')
    st = {s['index']: s for s in j.get('streams', [])}
    pk = collections.defaultdict(list)
    for x in j.get('packets', []): pk[x['stream_index']].append(x)
    return st, pk, r.stderr.decode()[:200]
n = bad = 0; werr = collections.Counter()
cache = {}
for line in open(D + 'remux/manifest.tsv'):
    src, out, maps = line.rstrip('\n').split('\t')
    if maps.startswith('WERR'):
        werr[maps[:70]] += 1; print('WERR', src, out.split('.')[-2], maps[:150]); continue
    n += 1
    if src not in cache: cache = {src: probe(D + src)}
    st0, pk0, _ = cache[src]
    st1, pk1, err1 = probe(D + out)
    msgs = []
    if err1.strip(): msgs.append('ffprobe: ' + err1.strip().replace('\n', ' ')[:160])
    # match streams by codec + crc of first packet
    used = set()
    wanted = len(maps.split(','))
    if len(st1) != wanted: msgs.append(f'streams {len(st1)} vs written {wanted}')
    for i1, s1 in st1.items():
        b = pk1[i1]
        cand = [i0 for i0, s0 in st0.items() if i0 not in used and s0['codec_name'] == s1['codec_name'] and pk0[i0] and b and pk0[i0][0]['data_hash'] == b[0]['data_hash']]
        if not cand:
            cand = [i0 for i0, s0 in st0.items() if i0 not in used and s0['codec_name'] == s1['codec_name']]
        if not cand: msgs.append(f"{s1['codec_name']}: no source stream"); continue
        i0 = cand[0]; used.add(i0); a = pk0[i0]; tag = s1['codec_name']
        if len(a) != len(b): msgs.append(f'{tag} packets {len(b)} vs src {len(a)}')
        off = None
        for k, (x, y) in enumerate(zip(a, b)):
            if x['data_hash'] != y['data_hash']: msgs.append(f'{tag} pkt {k} data differs ({x["size"]} vs {y["size"]})'); break
            if s1['codec_type'] == 'video' and ('K' in x['flags']) != ('K' in y['flags']): msgs.append(f'{tag} pkt {k} key {x["flags"]} vs {y["flags"]}'); break
            if 'pts_time' in x and 'pts_time' in y:
                d = float(y['pts_time']) - float(x['pts_time'])
                if off is None: off = d
                if abs(d - off) > 0.0021: msgs.append(f'{tag} pkt {k}/{len(a)} pts {y["pts_time"]} vs src {x["pts_time"]} (start offset {off:.4f})'); break
            elif ('pts_time' in x) != ('pts_time' in y): msgs.append(f'{tag} pkt {k} pts presence'); break
        for f in ('width', 'height', 'channels', 'sample_rate', 'pix_fmt', 'profile'):
            if f in s0_ if False else False: pass
        s0 = st0[i0]
        for f in ('width', 'height', 'channels', 'sample_rate', 'pix_fmt', 'profile', 'r_frame_rate'):
            if s0.get(f) != s1.get(f) and not (f == 'r_frame_rate'): msgs.append(f'{tag} {f} {s1.get(f)} vs src {s0.get(f)}')
    if msgs: bad += 1; print(out.replace('remux/', ''), ' | '.join(msgs)[:400])
print(n, 'remuxes', bad, 'with differences')
