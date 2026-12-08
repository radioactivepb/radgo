# Regenerates the TestChrome cases: writes t.html with twelve <script>
# elements loading data: URLs under different integrity values, then
#   google-chrome --headless --no-sandbox --dump-dom file://$PWD/t.html
# prints the indices of the scripts that ran. Chrome 158 ran all but 5
# and 11.
import hashlib, base64
def h(alg, d): return base64.b64encode(hashlib.new(alg, d).digest()).decode()
def hu(alg, d): return base64.urlsafe_b64encode(hashlib.new(alg, d).digest()).decode()
html = ['<body><script>window.ok=[]</script>']
for i in range(12):
    d = b"window.ok.push(%d);" % i
    v = ['sha256-' + h('sha256', d),
         'sha256-' + h('sha256', d).rstrip('='),
         'sha384-' + hu('sha384', d),
         'SHA256-' + h('sha256', d),
         'sha256-' + h('sha256', d) + '?foo',
         'sha256-' + h('sha256', d) + ' sha384-AAAA',
         'sha256-AAAA sha384-' + h('sha384', d),
         'md5-AAAA',
         'sha256-' + h('sha256', d) + '  ',
         'sha512-' + h('sha512', d) + '\tsha256-AAAA',
         'sha256-' + hu('sha256', d),
         'sha256-' + h('sha256', d)[:-1] + 'x'][i]
    html.append('<script crossorigin="anonymous" integrity="%s" src="data:text/javascript;base64,%s"></script>'
                % (v, base64.b64encode(d).decode()))
html.append('<script>document.body.textContent=JSON.stringify(window.ok)</script>')
open('t.html', 'w').write(''.join(html))
