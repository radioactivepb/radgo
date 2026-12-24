package render

import (
	"strings"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// The stroke font stands in for the shape fonts (SHX) of CAD programs, such
// as txt and simplex, which are not free to pass on. It was drawn for this
// package on a grid of small numbers: capitals are 4 wide and 6 high.
//
// Each character has its width and then its lines. A point is two digits,
// x and y; the letters a and b are the rows 1 and 2 below the baseline.
const (
	strokeCap = 6.0 // the height of capitals
	strokeGap = 2   // between characters
)

const strokeFont = `
A 4 0004264440 0242
B 4 00063645443303 3342413000
C 4 4130100105163645
D 4 00062644422000
E 4 46060040 0333
F 4 460600 0333
G 4 45361605011030414323
H 4 0006 4046 0343
I 2 0020 1016 0626
J 3 0110203136
K 4 0006 4602 1340
L 4 060040
M 4 0006234640
N 4 00064046
O 4 100105163645413010
P 4 00063645443303
Q 4 100105163645413010 2240
R 4 00063645443303 1340
S 4 011030414233130405163645
T 4 0646 2620
U 4 060110304146
V 4 062046
W 4 0610233046
X 4 0046 0640
Y 4 062346 2320
Z 4 06460040
0 3 100105162635312010
1 2 051610 0020
2 4 05163645440040
3 4 0516364544334241301001 1333
4 4 30360242
5 4 460604344341301001
6 4 4536160501103041423303
7 4 064610
8 4 133344453616050413020110304142 4233
9 4 0110304145361605041343
a 3 3430 3324140301102031
b 3 0600 0110203133241403
c 3 3324140301102031
d 3 3630 3324140301102031
e 3 0232332414030110 1030
f 2 261510 0424
g 3 343a2b0b 3324140301102031
h 3 0600 0314243330
i 0 0004 0605
j 1 141a0b 1615
k 3 0600 0134 1230
l 1 060110
m 4 0400 03142320 23344340
n 3 0400 0314243330
o 3 100103142433312010
p 3 040b 0314243331201001
q 3 343b 3324140301102031
r 2 0400 031424
s 3 0020312212031434
t 2 161120 0424
u 3 0401102031 3430
v 2 041024
w 4 0410223044
x 3 0034 0430
y 3 0401102031 343a2b0b
z 3 04340030
! 0 0602 0100
" 2 0604 2624
# 4 1016 3036 0242 0444
$ 4 011030414233130405163645 2620
% 4 0046 0605151606 3130404131
& 4 4004051626353401102042
' 0 0604
( 1 16050110
) 1 06151100
* 4 2125 0244 0442
+ 4 0343 2521
, 1 11100a
- 3 0333
. 0 0100
/ 4 0046
: 0 0100 0403
; 1 11100a 1413
< 3 350331
= 4 0242 0444
> 3 053301
? 4 051636454422 2120
@ 4 40100105163645423133 3323122131
[ 1 16060010
\ 4 0640
] 1 06161000
^ 4 042644
_ 4 0a4a
` + "`" + ` 1 0615
{ 2 26151403121120
| 0 0b06
} 2 06151423121100
~ 4 02133243
° 2 0516251405
± 4 0444 2622 0141
Ø 4 100105163645413010 0046
× 4 0145 0541
µ 3 040b 01102031 3430
μ 3 040b 01102031 3430
Ω 4 001012030516364543323040
` + "\ufffd 4 0006464000\n" + ` 2`

// strokeGlyphs is made from strokeFont by the first use.
func strokeGlyphs() map[rune]*glyph {
	m := map[rune]*glyph{}
	for _, l := range strings.Split(strings.TrimPrefix(strokeFont, "\n"), "\n") {
		r := []rune(l)
		f := strings.Fields(string(r[1:]))
		g := &glyph{stroke: true, advance: float64(f[0][0]-'0') + strokeGap}
		for _, line := range f[1:] {
			num := func(i int) float64 {
				if c := line[i]; c >= 'a' {
					return -float64(c - 'a' + 1)
				}
				return float64(line[i] - '0')
			}
			var segs []seg
			prev := drawing.Point{X: num(0), Y: num(1)}
			for i := 2; i < len(line); i += 2 {
				q := drawing.Point{X: num(i), Y: num(i + 1)}
				segs = append(segs, seg{a: prev, d: q})
				prev = q
			}
			g.lines = append(g.lines, segs)
		}
		m[r[0]] = g
	}
	m['\u00a0'] = m[' ']
	return m
}
