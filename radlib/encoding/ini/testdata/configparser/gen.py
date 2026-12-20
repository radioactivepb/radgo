# Writes mutated INI files: python3 -I gen.py OUT_DIR SEED COUNT
import os, random, sys
random.seed(int(sys.argv[2]))
seeds = [
b"""[DEFAULT]
ServerAliveInterval = 45
Compression = yes

[forge.example]
User = hg

[topsecret.server.example]
Port = 50022
ForwardX11 = no
""",
b"""[Simple Values]
key=value
spaces in keys=allowed
spaces in values=allowed as well
spaces around the delimiter = obviously
you can also use : to delimit keys from values

[All Values Are Strings]
values like this: 1000000
or this: 3.14159265359
are they treated as numbers? : no
integers, floats and booleans are held as: strings
can use the API to get converted values directly: true

[Multiline Values]
chorus: I'm a lumberjack, and I'm okay
    I sleep all night and I work all day

[No Values]
key_without_value
empty string value here =

[You can use comments]
# like this
; or this

# By default only in an empty line.
# Inline comments can be harmful because they prevent users
# from using the delimiting characters as parts of values.
# That being said, this can be customized.

    [Sections Can Be Indented]
        can_values_be_as_well = True
        does_that_mean_anything_special = False
        purpose = formatting for readability
        multiline_values = are
            handled just fine as
            long as they are indented
            deeper than the first line
            of a value
        # Did I mention we can indent comments, too?
""",
b"""[Unit]
Description=A thing
After=network.target
Wants=a.service
Wants=b.service

[Service]
ExecStart=/usr/bin/thing --flag "quoted arg"
Environment="A=1" "B=2"
Restart=on-failure

[Install]
WantedBy=multi-user.target
""",
b"""; php-like
extension=foo.so
[Date]
date.timezone = "UTC"
[a b]
x = 1
y : 2
z=3

w =


v
""",
]
alpha = b'abc019_-+.:=[]"\'\\#;, \n\t\r%@'
out = sys.argv[1]
os.makedirs(out, exist_ok=True)
for i in range(int(sys.argv[3])):
    b = bytearray(random.choice(seeds))
    for _ in range(random.randint(1, 4)):
        op = random.randint(0, 3)
        p = random.randint(0, len(b))
        if op == 0:
            b[p:p] = bytes([random.choice(alpha)])
        elif op == 1 and p < len(b):
            del b[p]
        elif op == 2 and p < len(b):
            b[p] = random.choice(alpha)
        else:
            q = random.randint(0, len(b)); b[p:p] = b[q:q+random.randint(1, 30)]
    open(os.path.join(out, '%06d.ini' % i), 'wb').write(bytes(b))
