import sys, os, subprocess, json, zlib
D = '/root/work/fmt/corp/med/'
n = bad = 0
only = sys.argv[1] if len(sys.argv) > 1 else ''
for line in open(D + 'manifest.tsv'):
    name, desc = line.rstrip('\n').split('\t')
    if only and only not in name: continue
    if not os.path.exists(D + name + '.dump'): continue
    n += 1
    dump = open(D + name + '.dump').read().split('\n')
    errs = [l for l in dump if l.startswith('ERR')]
    p = subprocess.run(['ffprobe', '-v', 'error', '-show_streams', '-show_packets', '-show_data_hash', 'CRC32', '-of', 'json', D + name], capture_output=True)
    j = json.loads(p.stdout or '{}')
    streams = j.get('streams', [])
    fpk = {}
    for pk in j.get('packets', []):
        fpk.setdefault(pk['stream_index'], []).append(pk)
    tracks = [l.split() for l in dump if l.startswith('T ')]
    rpk = {}
    for l in dump:
        if l.startswith('P '):
            f = l.split(); rpk.setdefault(int(f[1]), []).append(f)
    msgs = []
    if errs: msgs.append(errs[0])
    # map tracks in order
    media = [s for s in streams if s.get('codec_type') in ('video', 'audio')]
    rt = [t for t in tracks if t[2] in ('video', 'audio')]
    if len(media) != len(rt): msgs.append(f'tracks {len(rt)} vs ffprobe {len(media)}')
    for s, t in zip(media, rt):
        tid = int(t[1]); a = rpk.get(tid, []); b = fpk.get(s['index'], [])
        tag = f"{s['codec_name']}#{tid}"
        if s['codec_type'] != t[2]: msgs.append(f'{tag} kind {t[2]}')
        if s['codec_type'] == 'video':
            if f"{s['width']}x{s['height']}" != t[8]: msgs.append(f"{tag} size {t[8]} vs {s['width']}x{s['height']}")
        else:
            kv = dict(x.split('=') for x in t[4:] if '=' in x)
            if int(kv['sr']) != int(s['sample_rate']) and s['codec_name'] != 'opus': msgs.append(f"{tag} sr {kv['sr']} vs {s['sample_rate']}")
            if int(kv['ch']) != int(s['channels']): msgs.append(f"{tag} ch {kv['ch']} vs {s['channels']}")
        if len(a) != len(b): msgs.append(f'{tag} packets {len(a)} vs ffprobe {len(b)}')
        off = None
        for k, (x, y) in enumerate(zip(a, b)):
            crc = '%08x' % int(y['data_hash'].split(':')[1], 16)
            if int(x[6]) != int(y['size']) or x[7] != crc:
                msgs.append(f'{tag} pkt {k} data size {x[6]} crc {x[7]} vs {y["size"]} {crc}'); break
            key = 'K' in y.get('flags', '')
            if (x[5] == 'true') != key and s['codec_type'] == 'video':
                msgs.append(f'{tag} pkt {k} key {x[5]} vs {y.get("flags")}'); break
            if 'pts_time' in y:
                d = float(x[2]) - float(y['pts_time'])
                if off is None: off = d
                if abs(d - off) > 0.0015:
                    msgs.append(f'{tag} pkt {k} pts {x[2]} vs {y["pts_time"]} (offset at start {off:.4f})'); break
            if 'dts_time' in y and 'pts_time' in y:
                if abs((float(x[2]) - float(x[3])) - (float(y['pts_time']) - float(y['dts_time']))) > 0.0015:
                    msgs.append(f'{tag} pkt {k} pts-dts {float(x[2]) - float(x[3]):.4f} vs {float(y["pts_time"]) - float(y["dts_time"]):.4f}'); break
            if 'duration_time' in y and float(x[4]) != 0 and abs(float(x[4]) - float(y['duration_time'])) > 0.0015:
                msgs.append(f'{tag} pkt {k}/{len(b)} dur {x[4]} vs {y["duration_time"]}'); break
        if off is not None and abs(off) > 0.0015: msgs.append(f'{tag} pts offset {off:.4f}')
        if 'duration' in s and int(t[5].split('=')[1]) and int(t[4].split('=')[1]):
            rd = int(t[5].split('=')[1]) / int(t[4].split('=')[1])
            if abs(rd - float(s['duration'])) > 0.06: msgs.append(f'{tag} duration {rd:.3f} vs {s["duration"]}')
    if msgs:
        bad += 1; print(name, '[' + desc + ']', ' | '.join(msgs)[:420])
print(n, 'files', bad, 'with differences')
