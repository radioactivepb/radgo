"""Records what kitty's screen does in kitty's own tests.

Run with kitty's Python and its source at hand:

    kitty +launch record_kitty.py SOURCE OUTPUT

SOURCE is the directory of kitty's source with kitty_tests in it. OUTPUT gets a
line of JSON for each screen that a test makes: what was written to it and what
it showed after each step. Command vtsuite plays them to a vt.Screen. Nothing of
kitty is in this file, or in the repository.
"""
import base64
import hashlib
import importlib
import json
import sys
import unittest

source, output = sys.argv[-2:]
sys.path.insert(0, source)

import kitty.fast_data_types as fast  # noqa: E402
import kitty_tests  # noqa: E402

out = open(output, "w")
MODULES = ("parser", "screen", "multicell", "graphics")

# Methods of kitty's Screen that a test calls instead of writing the sequence.
def number(final, prefix=""):
    return lambda n=1, *a: f"\x1b[{prefix}{n}{final}"


def erase(final):
    return lambda how=0, private=False: f"\x1b[{'?' if private else ''}{how}{final}"


def mode(final):
    # The tests also give a private mode as kitty numbers it, n << 5.
    return lambda n, private=False: f"\x1b[?{n >> 5}{final}" if n >= 32 else f"\x1b[{'?' if private else ''}{n}{final}"


SEQUENCES = {
    "draw": lambda text: text if all(c >= " " and c != "\x7f" for c in text) else None,
    "reset": lambda: "\x1bc",
    "carriage_return": lambda: "\r",
    "linefeed": lambda: "\n",
    "index": lambda: "\x1bD",
    "reverse_index": lambda: "\x1bM",
    "backspace": lambda: "\b",
    "tab": lambda: "\t",
    "cursor_position": lambda line=1, column=1: f"\x1b[{line};{column}H",
    "cursor_move": lambda n=1, way=-1: f"\x1b[{n}{'D' if way < 0 else 'C'}",
    "cursor_forward": number("C"),
    "cursor_up": number("A"),
    "cursor_down": number("B"),
    "apply_sgr": lambda s: f"\x1b[{s}m",
    "select_graphic_rendition": lambda *a: f"\x1b[{';'.join(map(str, a))}m",
    "delete_characters": number("P"),
    "insert_characters": number("@"),
    "erase_characters": number("X"),
    "insert_lines": number("L"),
    "delete_lines": number("M"),
    "reverse_scroll": lambda n=1, fill=False: f"\x1b[{n}{'+' if fill else ''}T",
    "erase_in_line": erase("K"),
    "erase_in_display": erase("J"),
    "set_margins": lambda top=0, bottom=0: f"\x1b[{top or ''};{bottom or ''}r",
    "clear_tab_stop": lambda how=0: f"\x1b[{how}g",
    "set_tab_stop": lambda: "\x1bH",
    "reset_tab_stops": lambda: "\x1b[?5W",
    "set_mode": mode("h"),
    "reset_mode": mode("l"),
}
# Those that change the screen in ways no sequence has.
UNPLAYABLE = {"erase_last_command", "pause_rendering", "clear_scrollback", "garbage_collect_text_cache"}


class Recorder:
    def __init__(self, callbacks, lines, columns, scrollback, cell_width, cell_height, *rest):
        self.__dict__.update(
            rec_real=RealScreen(callbacks, lines, columns, scrollback, cell_width, cell_height, *rest),
            rec_events=[], rec_lines=None, rec_playable=True, rec_pending=b"", rec_said=b"", rec_cell=(cell_width, cell_height),
            rec_begin={"test": current, "cols": columns, "rows": lines, "scrollback": scrollback,
                   "cellw": cell_width, "cellh": cell_height},
        )
        self.__dict__["rec_was"] = self.rec_place()
        write = getattr(callbacks, "write", None)
        if write:
            def heard(data):
                self.__dict__["rec_said"] += bytes(data)
                write(data)
            callbacks.write = heard
        screens.append(self)

    def rec_place(self):
        c = self.rec_real.cursor
        return c.x, c.y

    def __setattr__(self, name, value):
        setattr(self.rec_real, name, value)

    def __getattr__(self, name):
        at = getattr(self.rec_real, name)
        if name == "test_commit_write_buffer":
            def commit(data, buffer):
                n = at(data, buffer)
                self.rec_moved()
                self.__dict__["rec_pending"] = self.rec_pending + bytes(data[:n])
                return n
            return commit
        if name == "test_parse_written_data":
            def parse(*a):
                r = at(*a)
                data, self.__dict__["rec_pending"] = self.rec_pending, b""
                self.rec_note({"out": base64.b64encode(data).decode()})
                return r
            return parse
        if name == "resize":
            def resize(lines, columns):
                self.rec_moved()
                r = at(lines, columns)
                self.rec_note({"cols": columns, "rows": lines})
                return r
            return resize
        if name == "toggle_alt_screen":
            def toggle(*a):
                self.rec_moved()
                on = self.rec_real.is_main_linebuf()
                r = at(*a)
                self.rec_note({"out": base64.b64encode(f"\x1b[?1049{'h' if on else 'l'}".encode()).decode()})
                return r
            return toggle
        if name in UNPLAYABLE:
            self.__dict__["rec_playable"] = False
        if name in SEQUENCES:
            def call(*a, **kw):
                self.rec_moved()
                r = at(*a, **kw)
                seq = SEQUENCES[name](*a, **kw)
                if seq is None:
                    self.__dict__["rec_playable"] = False
                else:
                    self.rec_note({"out": base64.b64encode(seq.encode("utf-8", "surrogatepass")).decode()})
                return r
            return call
        return at

    def rec_moved(self):
        """The test has put the cursor elsewhere itself."""
        if self.rec_place() != self.rec_was:
            x, y = self.__dict__["rec_was"] = self.rec_place()
            self.rec_events.append({"out": base64.b64encode(f"\x1b[{y + 1};{x + 1}H".encode()).decode()})

    def rec_note(self, event):
        if not self.rec_playable:
            return
        s = self.rec_real
        x, y = self.rec_place()
        self.__dict__["rec_was"] = (x, y)
        event["x"], event["y"] = x, y
        lines = [cells(s, i) for i in range(s.lines)]
        if lines != self.rec_lines:
            event["lines"] = lines
            self.__dict__["rec_lines"] = lines
        event["history"] = s.historybuf.count
        event["reply"] = base64.b64encode(self.rec_said).decode()
        self.__dict__["rec_said"] = b""
        event["images"] = images(s, *self.rec_cell)
        event["sized"] = sized(s)
        self.rec_events.append(event)


def cells(s, y):
    """The text of each cell of a row, and its style."""
    line, text, style = s.line(y), [c["text"] for c in s.cpu_cells(y)], []
    for x in range(s.columns):
        c = line.cursor_from(x)
        style.append([c.bold, c.dim, c.italic, c.reverse, c.strikethrough, c.decoration, c.fg, c.bg, c.decoration_fg])
    return {"text": text, "style": style}


def sized(s):
    """The cells that belong to text of another size."""
    found = []
    for y in range(s.lines):
        for x, c in enumerate(s.cpu_cells(y)):
            m = c["mcd"]
            if m and (m["scale"] > 1 or not m["natural_width"]):
                found.append([x, y, m["width"], m["scale"], m["subscale_n"], m["subscale_d"],
                              m["vertical_align"], m["horizontal_align"], c["x"], c["y"]])
    return found


def images(s, cw, ch):
    """Where images are, in pixels, with what part of them."""
    w, h = s.columns, s.lines
    try:
        layers = s.grman.update_layers(0, -1, 1, 2 / w, 2 / h, w, h, cw, ch)
    except Exception:
        return None
    found = []
    for l in layers:
        d, r = l["dest_rect"], l["src_rect"]
        found.append({
            "z": l["z_index"],
            "dest": [round((d["left"] + 1) / 2 * w * cw), round((1 - d["top"]) / 2 * h * ch),
                     round((d["right"] + 1) / 2 * w * cw), round((1 - d["bottom"]) / 2 * h * ch)],
            "src": [round(r[k], 4) for k in ("left", "top", "right", "bottom")],
        })
    return {"count": s.grman.image_count, "shown": found}


# What each key sends, as the keyboard tests ask.

keys = []
encode = fast.encode_key_for_tty


def recorded(*a, **kw):
    r = encode(*a, **kw)
    keys.append({"key": {"key": a[0], **kw} if a else kw, "bytes": base64.b64encode(r.encode()).decode()})
    return r


fast.encode_key_for_tty = recorded
module = importlib.import_module("kitty_tests.keys")
unittest.defaultTestLoader.loadTestsFromModule(module).run(unittest.TestResult())
names = {n[10:]: getattr(fast, n) for n in dir(fast) if n.startswith("GLFW_FKEY_")}
mods = {n[9:]: getattr(fast, n) for n in dir(fast) if n.startswith("GLFW_MOD_")}
out.write(json.dumps({"test": "keys", "keys": keys, "mods": mods, "names": names}) + "\n")

RealScreen = kitty_tests.Screen
kitty_tests.Screen = Recorder
current, screens = "", []

for name in MODULES:
    module = importlib.import_module("kitty_tests." + name)
    for suite in unittest.defaultTestLoader.loadTestsFromModule(module):
        for test in suite:
            current, screens = f"{name}.{test._testMethodName}", []
            result = unittest.TestResult()
            test.run(result)
            if result.skipped:
                print(current, "skipped:", result.skipped[0][1], file=sys.stderr)
            for what in result.errors + result.failures:
                print(current, what[1].strip().splitlines()[-1], file=sys.stderr)
            for i, s in enumerate(screens):
                if s.rec_events:
                    s.rec_begin["screen"], s.rec_begin["events"], s.rec_begin["whole"] = i, s.rec_events, s.rec_playable
                    out.write(json.dumps(s.rec_begin) + "\n")
