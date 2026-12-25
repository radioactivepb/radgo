"""Records what xterm shows for the pages of vttest.

Run inside an xterm of 80 by 24 that answers questions about its cells:

    xterm -geometry 80x24 -xrm '*allowWindowOps: true' \\
          -xrm '*checksumExtension: 23' -xrm '*decTerminalID: 520' \\
          -xrm '*boldColors: false' -e python3 record_xterm.py PAGES OUTPUT

PAGES is what vtsuite pages writes. OUTPUT gets the same lines, but with
the rows that xterm shows.
"""
import base64
import json
import os
import re
import select
import sys
import termios
import tty

COLS, ROWS = 80, 24

# xterm keeps line drawing characters, and the pound sign, as 1 to 31.
LINES = " ◆▒␉␌␍␊°±␤␋┘┐┌└┼⎺⎻─⎼⎽├┤┴┬│≤≥π≠£·"
fd = os.open("/dev/tty", os.O_RDWR)


def send(data):
    while data:
        data = data[os.write(fd, data):]


def until(end, seconds=5):
    """What xterm answers, up to a match of end."""
    got = b""
    while not re.search(end, got[-200:]):
        if not select.select([fd], [], [], seconds)[0]:
            raise TimeoutError(got[-200:])
        got += os.read(fd, 65536)
    return got


serial = 1000


def sync(seconds=5):
    """Waits until xterm has read all, and drops its answers."""
    global serial
    serial += 1
    send(b"\x1b[%d;1;1;1;1;1*y" % serial)
    until(rb"\x1bP%d!~[0-9A-F]*\x1b\\" % serial, seconds)


def show(data):
    # The Screen has no 132 columns (DECCOLM). Neither has xterm unless a
    # program allows them.
    data = data.replace(b"\x1b[?40h", b"")
    # Out of VT52 mode, 7 bits, the highest level, the whole screen.
    send(b"\x1b<\x1b F\x18\x1b[?1049l\x1b[?3l\x1b[65;1\"p\x1bc\x1b[8;%d;%dt\x1b[?40l" % (ROWS, COLS))
    sync()
    for i in range(0, len(data), 4096):
        send(data[i:i + 4096])
    send(b"\x1b<\x1b F")
    try:
        sync(1)
    except TimeoutError:
        # A VT100, which xterm is after VT52 mode, knows no checksums.
        send(b"\x1b[65;1\"p")
        sync()
    send(b"\x1b[?6l\x1b[?69l\x1b[?8452l")
    sync()


def dump():
    rows = []
    for y in range(1, ROWS + 1):
        # The characters without attributes, as they are, blanks too.
        send(b"\x1b[23#y" + b"".join(b"\x1b[%d;1;%d;%d;%d;%d*y" % (x, y, x, y, x) for x in range(1, COLS + 1)))
        got = until(rb"\x1bP%d!~[0-9A-F]*\x1b\\" % COLS)
        sums = [int(n, 16) for n in re.findall(rb"!~([0-9A-F]+)", got)]
        send(b"".join(b"\x1b[%d;%d;%d;%d#|" % (y, x, y, x) for x in range(1, COLS + 1)))
        got = b""
        while got.count(b"m") < COLS:
            got += until(rb"m")
        sgr = re.findall(rb"\x1b\[([0-9:;]*)m", got)
        rows.append({
            "Text": "".join(chr(n) if n >= 32 else LINES[n] for n in sums).rstrip(" "),
            "SGR": {x: s.decode()[2:] for x, s in enumerate(sgr) if s != b"0"},
        })
    return rows


old = termios.tcgetattr(fd)
tty.setraw(fd)
try:
    with open(sys.argv[2], "w") as out:
        test, data = None, b""
        for line in open(sys.argv[1]):
            page = json.loads(line)
            if page["Test"] != test:
                test, data = page["Test"], b""
            data += base64.b64decode(page["Out"] or "")
            try:
                show(data)
                page["Rows"] = dump()
            except TimeoutError as e:
                page["Rows"], page["Error"] = [], str(e)
            out.write(json.dumps(page) + "\n")
            out.flush()
finally:
    termios.tcsetattr(fd, termios.TCSANOW, old)
