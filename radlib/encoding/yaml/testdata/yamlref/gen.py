# Mutates yaml-test-suite inputs: python3 -I gen.py OUT_DIR SEED COUNT SUITE_DIR
import os, random, sys
random.seed(int(sys.argv[2]))
srcs = []
for d, _, fs in os.walk(sys.argv[4]):
    if 'in.yaml' in fs and '.git' not in d:
        srcs.append(open(os.path.join(d, 'in.yaml'), 'rb').read())
alpha = b'abc019_-+.:=[]{}"\'\\#,\n \t&*!|>?%@~'
out = sys.argv[1]
os.makedirs(out, exist_ok=True)
for i in range(int(sys.argv[3])):
    b = bytearray(random.choice(srcs))
    for _ in range(random.randint(1, 3)):
        op = random.randint(0, 2)
        p = random.randint(0, len(b))
        if op == 0:
            b[p:p] = bytes([random.choice(alpha)])
        elif op == 1 and p < len(b):
            del b[p]
        elif p < len(b):
            b[p] = random.choice(alpha)
    open(os.path.join(out, '%06d.yaml' % i), 'wb').write(bytes(b))
