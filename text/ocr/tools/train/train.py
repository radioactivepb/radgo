"""Train the text/ocr character classifier and write model.bin.

model.bin layout (little-endian): magic "ROCR", uint32 version 1,
uint32 classes, uint32 len(charset UTF-8), charset bytes, then float32
tensors in order: conv1.w (16,1,3,3) conv1.b, conv2.w (32,16,3,3)
conv2.b, conv3.w (64,32,3,3) conv3.b, fc1.w (128,1024) fc1.b,
fc2.w (C,128) fc2.b. The last class is "not a character".
"""
import numpy as np, torch, torch.nn as nn, struct, glob, sys, time
from gen import CHARS
torch.set_num_threads(4)
C = len(CHARS) + 1

class Net(nn.Module):
    def __init__(s):
        super().__init__()
        s.c1 = nn.Conv2d(1, 16, 3, padding=1)
        s.c2 = nn.Conv2d(16, 32, 3, padding=1)
        s.c3 = nn.Conv2d(32, 64, 3, padding=1)
        s.f1 = nn.Linear(1024, 128)
        s.f2 = nn.Linear(128, C)
        s.drop = nn.Dropout(0.3)
    def forward(s, x):
        p = nn.functional.max_pool2d
        r = torch.relu
        x = p(r(s.c1(x)), 2)
        x = p(r(s.c2(x)), 2)
        x = p(r(s.c3(x)), 2)
        x = x.flatten(1)
        x = s.drop(r(s.f1(x)))
        return s.f2(x)

def load():
    Xs, Ys = [], []
    for f in sorted(glob.glob('data_*.npz')):
        d = np.load(f)
        Xs.append(d['X']); Ys.append(d['Y'])
    X = np.concatenate(Xs).astype(np.float32) / 255.0
    Y = np.concatenate(Ys).astype(np.int64)
    return torch.from_numpy(X[:, None]), torch.from_numpy(Y)

def main():
    X, Y = load()
    n = len(Y)
    perm = torch.randperm(n)
    X, Y = X[perm], Y[perm]
    nv = min(10000, n // 10)
    Xv, Yv, Xt, Yt = X[:nv], Y[:nv], X[nv:], Y[nv:]
    net = Net()
    epochs = int(sys.argv[1]) if len(sys.argv) > 1 else 12
    opt = torch.optim.Adam(net.parameters(), 2e-3)
    sched = torch.optim.lr_scheduler.OneCycleLR(opt, 3e-3, total_steps=epochs * ((len(Yt) + 255) // 256))
    lossf = nn.CrossEntropyLoss(label_smoothing=0.05)
    for ep in range(epochs):
        net.train()
        t = time.time()
        p = torch.randperm(len(Yt))
        for i in range(0, len(Yt), 256):
            idx = p[i:i + 256]
            xb = Xt[idx]
            # small random shifts
            if True:
                dx, dy = np.random.randint(-1, 2, 2)
                xb = torch.roll(xb, shifts=(int(dy), int(dx)), dims=(2, 3))
            opt.zero_grad()
            loss = lossf(net(xb), Yt[idx])
            loss.backward()
            opt.step()
            sched.step()
        net.eval()
        with torch.no_grad():
            pr = torch.cat([net(Xv[i:i + 1000]).argmax(1) for i in range(0, nv, 1000)])
        acc = (pr == Yv).float().mean().item()
        print(f'epoch {ep} loss {loss.item():.3f} val {acc:.4f} {time.time() - t:.0f}s', flush=True)
    # confusion summary
    wrong = {}
    for a, b in zip(Yv.tolist(), pr.tolist()):
        if a != b:
            k = (CHARS[a] if a < len(CHARS) else '~') + '>' + (CHARS[b] if b < len(CHARS) else '~')
            wrong[k] = wrong.get(k, 0) + 1
    print(sorted(wrong.items(), key=lambda x: -x[1])[:40])
    cs = CHARS.encode('utf-8')
    with open('model.bin', 'wb') as f:
        f.write(b'ROCR' + struct.pack('<III', 1, C, len(cs)) + cs)
        for t in [net.c1.weight, net.c1.bias, net.c2.weight, net.c2.bias, net.c3.weight, net.c3.bias,
                  net.f1.weight, net.f1.bias, net.f2.weight, net.f2.bias]:
            f.write(t.detach().numpy().astype('<f4').tobytes())
    # reference outputs for the Go test
    with torch.no_grad():
        ref = net(Xv[:8]).numpy()
    np.save('ref_in.npy', (Xv[:8, 0].numpy() * 255).astype(np.uint8))
    np.save('ref_out.npy', ref)

if __name__ == '__main__':
    main()
