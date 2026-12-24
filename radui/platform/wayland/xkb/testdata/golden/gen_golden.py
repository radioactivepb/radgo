# Regenerate with: python3 gen_golden.py us.xkb us.golden de.xkb de.golden us_ru.xkb us_ru.golden fr.xkb fr.golden us_de.xkb us_de.golden
# Keymaps come from: xkbcli compile-keymap --layout <layout> [--options ...] (libxkbcommon 1.6).
# Writes golden files: for each keymap, keycode and modifier combination,
# the keysym and UTF-8 libxkbcommon produces.
import ctypes, sys, json
x = ctypes.CDLL("libxkbcommon.so.0")
x.xkb_context_new.restype = ctypes.c_void_p
x.xkb_keymap_new_from_string.restype = ctypes.c_void_p
x.xkb_keymap_new_from_string.argtypes = [ctypes.c_void_p, ctypes.c_char_p, ctypes.c_int, ctypes.c_int]
x.xkb_state_new.restype = ctypes.c_void_p
x.xkb_state_new.argtypes = [ctypes.c_void_p]
x.xkb_state_update_mask.argtypes = [ctypes.c_void_p] + [ctypes.c_uint32]*6
x.xkb_state_key_get_one_sym.argtypes = [ctypes.c_void_p, ctypes.c_uint32]
x.xkb_state_key_get_one_sym.restype = ctypes.c_uint32
x.xkb_state_key_get_utf8.argtypes = [ctypes.c_void_p, ctypes.c_uint32, ctypes.c_char_p, ctypes.c_size_t]
x.xkb_keymap_mod_get_index.argtypes = [ctypes.c_void_p, ctypes.c_char_p]
x.xkb_keymap_mod_get_index.restype = ctypes.c_uint32
x.xkb_keymap_key_repeats.argtypes = [ctypes.c_void_p, ctypes.c_uint32]
ctx = x.xkb_context_new(0)
for path, out in zip(sys.argv[1::2], sys.argv[2::2]):
    text = open(path, 'rb').read()
    km = x.xkb_keymap_new_from_string(ctx, text, 1, 0)
    assert km
    st = x.xkb_state_new(km)
    idx = lambda n: x.xkb_keymap_mod_get_index(km, n.encode())
    combos = {"none": [], "Shift": ["Shift"], "Lock": ["Lock"], "Shift+Lock": ["Shift", "Lock"],
              "Mod5": ["Mod5"], "Shift+Mod5": ["Shift", "Mod5"], "Control": ["Control"],
              "Mod2": ["Mod2"], "Shift+Mod2": ["Shift", "Mod2"], "Control+Mod1": ["Control", "Mod1"]}
    lines = []
    buf = ctypes.create_string_buffer(64)
    for name, mods in combos.items():
        mask = 0
        for m in mods:
            mask |= 1 << idx(m)
        for group in (0, 1):
            # Lock and Mod2 are locked modifiers on real keyboards.
            dep = mask & ~((1 << idx("Lock")) | (1 << idx("Mod2")))
            loc = mask & ((1 << idx("Lock")) | (1 << idx("Mod2")))
            x.xkb_state_update_mask(st, dep, 0, loc, 0, 0, group)
            for kc in range(8, 256):
                sym = x.xkb_state_key_get_one_sym(st, kc)
                x.xkb_state_key_get_utf8(st, kc, buf, 64)
                u = buf.value.decode('utf-8', 'replace')
                if sym == 0 and not u:
                    continue
                lines.append(f"{name} {group} {kc} {sym:#x} {json.dumps(u)}")
    for kc in range(8, 256):
        lines.append(f"repeat {kc} {x.xkb_keymap_key_repeats(km, kc)}")
    open(out, 'w').write("\n".join(lines) + "\n")
