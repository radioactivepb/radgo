# Makes the files of this folder with GNU gettext's tools, from text
# written for these tests. Run from this folder:
#
#     python3 -I gen.py
#
# wrap.po is msgcat's own layout of the strings below; catalog.mo is what
# msgfmt --no-hash writes for catalog.po; sysdep.mo is what msgfmt writes
# for sysdep.po, with the system-dependent tables of minor revision 1.
# Made with GNU gettext 0.21.
import subprocess

HEADER = '''msgid ""
msgstr ""
"Project-Id-Version: radgo test 1\\n"
"POT-Creation-Date: 2026-01-02 03:04+0000\\n"
"Language: de\\n"
"Content-Type: text/plain; charset=UTF-8\\n"
"Plural-Forms: nplurals=2; plural=(n != 1);\\n"
'''


def q(s):
    return '"' + s.replace('\\', '\\\\').replace('"', '\\"').replace('\n', '\\n').replace('\t', '\\t') + '"'


def entry(mid, mstr, *lines):
    return ''.join(l + '\n' for l in lines) + 'msgid %s\nmsgstr %s\n' % (q(mid), q(mstr))


LONG = [
    'A short string stays on the line of its keyword.',
    'A long string is broken at spaces so that no line of the file goes past seventy-nine columns, as msgcat does it.',
    'Two lines.\nThe second one is long enough that it has to be broken once more before the end of it.\n',
    'Das Straßenverzeichnis wurde nicht gefunden; bitte überprüfen Sie die Einstellungen für Österreich und die Schweiz.',
    '日本語の長い文章は空白がなくても行を分けることができます。全角文字は二桁として数えられます。もう少し長くします。',
    'See https://example.org/a/rather/long/path/that/may/be/broken/after/slashes/only.html for more.',
    'The reserved value org.example.Interface.Local and also lists.example.net, and so on, etc., go on.',
    'The key “%s” of schema “%s” (override file “%s”) is not known; ignoring the override for this key.',
    'Unbreakableunbreakableunbreakableunbreakableunbreakableunbreakableunbreakableunbreakable',
    'An option such as --output=FILE  or  -o  FILE names the file, {braces} and [brackets] too: yes.',
    'x' * 70 + ' "quoted" \\backslash\\ and a tab\there.',
    'Exactly at the limit: ' + 'a' * 49,
    'Exactly at the limit, one more: ' + 'a' * 40 + ' b',
]

wrap = [HEADER]
for i, s in enumerate(LONG):
    wrap.append(entry(s, s, '#. string %d' % i, '#: some/rather/long/path/to/a/file.go:%d other/file.go:7' % i))
wrap.append(entry('A "no-wrap" entry is left as long as it is, however long that happens to be, to the end.\nAnd on.',
                  'Unchanged, however long that happens to be, to the very end of the string, and further.', '#, no-wrap'))
wrap.append('#| msgctxt "menu"\n#| msgid "The old text of this message, which was long enough to need wrapping of its own."\n'
            + entry('New text', 'Neuer Text', '#, fuzzy').replace('#, fuzzy\n', ''))
wrap[-1] = '#, fuzzy\n' + wrap[-1]
wrap.append('#~ msgid "An obsolete message whose text is long enough to be wrapped over two lines, like any."\n'
            '#~ msgstr "Alt"\n')
canon = subprocess.run(['msgcat', '-'], input='\n'.join(wrap).encode(), capture_output=True, check=True).stdout
open('wrap.po', 'wb').write(canon)

catalog = [HEADER,
           entry('Open', 'Öffnen'),
           'msgctxt "menu"\n' + entry('Open', 'Datei öffnen'),
           'msgid "file"\nmsgid_plural "files"\nmsgstr[0] "Datei"\nmsgstr[1] "Dateien"\n',
           entry('Untranslated', ''),
           entry('Doubtful', 'Fraglich', '#, fuzzy'),
           'msgid "Split" "into " "pieces"\nmsgstr\n"in "\n"Stücken"\n',
           ]
open('catalog.po', 'w', encoding='utf-8').write('\n'.join(catalog))
subprocess.run(['msgfmt', '--no-hash', '-o', 'catalog.mo', 'catalog.po'], check=True)

sysdep = [HEADER,
          entry('plain', 'einfach'),
          entry('%<PRIu64> bytes', '%<PRIu64> Bytes', '#, c-format'),
          entry('%d of %d', '%Id von %Id', '#, c-format'),
          '#, c-format\nmsgctxt "disk"\nmsgid "%<PRId32> file, %<PRIx64>"\nmsgid_plural "%<PRId32> files, %<PRIx64>"\n'
          'msgstr[0] "%<PRId32> Datei, %<PRIx64>"\nmsgstr[1] "%<PRId32> Dateien, %<PRIx64>"\n',
          ]
open('sysdep.po', 'w', encoding='utf-8').write('\n'.join(sysdep))
subprocess.run(['msgfmt', '-o', 'sysdep.mo', 'sysdep.po'], check=True)
