# Mutates toml-test files: python3 -I gen.py OUT_DIR SEED COUNT TESTS_DIR
import os, random, sys
random.seed(int(sys.argv[2]))
root = sys.argv[4]  # an unpacked toml-test tests/ directory
srcs = []
for d, _, fs in os.walk(root):
    for f in fs:
        if f.endswith('.toml'):
            srcs.append(open(os.path.join(d, f), 'rb').read())
alpha = b'abc019_-+.:=[]{}"\'\\#,\n \tTZetxu' + b'eE'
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
    open(os.path.join(out, '%06d.toml' % i), 'wb').write(bytes(b))
