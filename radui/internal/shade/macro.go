package shade

// The preprocessor: #define, #undef, #if and its relatives. #version,
// #extension, #pragma and #line are passed over.

type macro struct {
	name   string
	params []string
	call   bool // it has a list of parameters, which can be empty
	body   []token
}

type preprocessor struct {
	in     []token
	out    []token
	macros map[string]*macro
	conds  []cond
	work   int // tokens looked at, so that macros can't go on and on
	nested int // arguments that are being filled in
}

// cond is an #if that has no #endif yet.
type cond struct {
	pos
	on    bool // what follows counts
	taken bool // a branch has counted
	outer bool // what is around it counts
	last  bool // #else was there
}

func preprocess(ts []token) []token {
	p := &preprocessor{in: ts, macros: map[string]*macro{}}
	p.macros["GL_ES"] = &macro{name: "GL_ES", body: []token{{kind: tNumber, text: "1", num: kInt, val: 1}}}
	for p.in[0].kind != tEOF {
		if t := p.in[0]; t.first && t.text == "#" {
			n := 1
			for !p.in[n].first {
				n++
			}
			line := p.in[1:n]
			p.in = p.in[n:]
			p.directive(t.pos, line)
			continue
		}
		// Up to the next directive, since a macro's arguments can go over
		// several lines.
		n := 1
		for p.in[n].kind != tEOF && !(p.in[n].first && p.in[n].text == "#") {
			n++
		}
		text := p.in[:n]
		p.in = p.in[n:]
		if p.on() {
			p.out = append(p.out, p.expand(text)...)
			if len(p.out) > maxTokens {
				text[0].fail("the text is too long once its macros are filled in")
			}
		}
	}
	if len(p.conds) > 0 {
		p.conds[len(p.conds)-1].fail("this #if has no #endif")
	}
	return append(p.out, p.in[0])
}

func (p *preprocessor) on() bool { return len(p.conds) == 0 || p.conds[len(p.conds)-1].on }

func (p *preprocessor) directive(at pos, line []token) {
	if len(line) == 0 {
		return
	}
	name, rest := line[0].text, line[1:]
	one := func() string {
		if len(rest) == 0 || rest[0].kind != tName {
			at.fail("#%s needs a name", name)
		}
		return rest[0].text
	}
	begin := func(is func() bool) {
		c := cond{pos: at, outer: p.on()}
		if c.outer {
			c.on = is()
			c.taken = c.on
		}
		if p.conds = append(p.conds, c); len(p.conds) > maxNested {
			at.fail("too many #if inside each other")
		}
	}
	last := func() *cond {
		if len(p.conds) == 0 {
			at.fail("#%s without an #if", name)
		}
		return &p.conds[len(p.conds)-1]
	}
	switch name {
	case "if":
		begin(func() bool { return p.condition(at, rest) })
		return
	case "ifdef":
		begin(func() bool { return p.macros[one()] != nil })
		return
	case "ifndef":
		begin(func() bool { return p.macros[one()] == nil })
		return
	case "elif", "else":
		c := last()
		if c.last {
			at.fail("#%s after #else", name)
		}
		c.last = name == "else"
		c.on = c.outer && !c.taken && (c.last || p.condition(at, rest))
		c.taken = c.taken || c.on
		return
	case "endif":
		last()
		p.conds = p.conds[:len(p.conds)-1]
		return
	}
	if !p.on() {
		return
	}
	switch name {
	case "define":
		p.define(at, one(), rest)
	case "undef":
		delete(p.macros, one())
	case "error":
		msg := ""
		for _, t := range rest {
			msg += " " + t.text
		}
		at.fail("#error%s", msg)
	case "version", "extension", "pragma", "line":
	default:
		at.fail("there is no #%s", name)
	}
}

func (p *preprocessor) define(at pos, name string, rest []token) {
	m := &macro{name: name}
	rest = rest[1:]
	if len(rest) > 0 && rest[0].text == "(" && !rest[0].spaced {
		m.call = true
		rest = rest[1:]
		for {
			if len(rest) == 0 {
				at.fail("the parameters of %s have no end", name)
			}
			t := rest[0]
			rest = rest[1:]
			if t.text == ")" {
				break
			}
			if t.text == "," && len(m.params) > 0 && len(rest) > 0 && rest[0].kind == tName {
				t, rest = rest[0], rest[1:]
			} else if len(m.params) > 0 {
				t.fail("%q doesn't belong in the parameters of %s", t.text, name)
			}
			if t.kind != tName {
				t.fail("%q is no name for a parameter", t.text)
			}
			m.params = append(m.params, t.text)
		}
	}
	for _, t := range rest {
		if t.text == "#" || t.text == "##" {
			t.fail("%s can't be used in a macro", t.text)
		}
	}
	m.body = rest
	p.macros[name] = m
}

// expand fills in the macros in ts.
func (p *preprocessor) expand(ts []token) []token {
	var out []token
	// What is still to be looked at, the next one last.
	todo := make([]token, 0, len(ts))
	push := func(ts []token) {
		for i := len(ts) - 1; i >= 0; i-- {
			todo = append(todo, ts[i])
		}
	}
	push(ts)
	for len(todo) > 0 {
		t := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if p.work++; p.work > 4*maxTokens || len(todo) > maxTokens {
			t.fail("the macros make too much text")
		}
		m := p.macros[t.text]
		if t.kind != tName || m == nil || t.hidden.has(t.text) {
			out = append(out, t)
			continue
		}
		var args [][]token
		if m.call {
			if len(todo) == 0 || todo[len(todo)-1].text != "(" {
				out = append(out, t) // only the name
				continue
			}
			args, todo = p.arguments(t, m, todo[:len(todo)-1])
		}
		h := &hidden{m.name, t.hidden}
		var made []token
		for _, b := range m.body {
			b.pos, b.first = t.pos, false
			i := -1
			for j, name := range m.params {
				if b.kind == tName && b.text == name {
					i = j
				}
			}
			if i < 0 {
				b.hidden = h
				made = append(made, b)
				continue
			}
			for _, a := range args[i] {
				a.hidden = join(a.hidden, m.name)
				made = append(made, a)
			}
			if len(made) > maxTokens {
				t.fail("the macros make too much text")
			}
		}
		push(made)
	}
	return out
}

func join(h *hidden, name string) *hidden {
	if h.has(name) {
		return h
	}
	return &hidden{name, h}
}

// arguments reads the arguments of m, whose bracket has been read, and fills
// in the macros in them.
func (p *preprocessor) arguments(at token, m *macro, todo []token) ([][]token, []token) {
	args := [][]token{nil}
	for depth := 0; ; {
		if len(todo) == 0 {
			at.fail("the arguments of %s have no end", m.name)
		}
		t := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if p.work++; p.work > 4*maxTokens {
			at.fail("the macros make too much text")
		}
		switch t.text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			if depth == 0 && t.text == ")" {
				if len(m.params) == 0 && len(args) == 1 && len(args[0]) == 0 {
					args = nil
				}
				if len(args) != len(m.params) {
					at.fail("%s takes %s, not %d", m.name, count(len(m.params), "argument"), len(args))
				}
				if p.nested++; p.nested > maxNested {
					at.fail("the macros are too deep inside each other")
				}
				for i := range args {
					args[i] = p.expand(args[i])
				}
				p.nested--
				return args, todo
			}
			depth--
		case ",":
			if depth == 0 {
				args = append(args, nil)
				continue
			}
		}
		args[len(args)-1] = append(args[len(args)-1], t)
	}
}

// condition works out what stands after #if.
func (p *preprocessor) condition(at pos, line []token) bool {
	var ts []token
	for i := 0; i < len(line); i++ {
		t := line[i]
		if t.text != "defined" {
			ts = append(ts, t)
			continue
		}
		name := ""
		if i+1 < len(line) && line[i+1].kind == tName {
			i++
			name = line[i].text
		} else if i+3 < len(line) && line[i+1].text == "(" && line[i+3].text == ")" {
			name = line[i+2].text
			i += 3
		} else {
			t.fail("defined needs a name")
		}
		v := token{kind: tNumber, pos: t.pos, num: kInt, text: "0"}
		if p.macros[name] != nil {
			v.val, v.text = 1, "1"
		}
		ts = append(ts, v)
	}
	ts = append(p.expand(ts), token{kind: tEOF, pos: at})
	c := &condReader{ts: ts}
	v := c.binary(0)
	if t := c.ts[0]; t.kind != tEOF {
		t.fail("%q doesn't belong in a condition of #if", t.text)
	}
	return v != 0
}

// condReader works out whole numbers.
type condReader struct {
	ts    []token
	depth int
}

var condLevels = [][]string{{"||"}, {"&&"}, {"|"}, {"^"}, {"&"}, {"==", "!="}, {"<", ">", "<=", ">="}, {"<<", ">>"}, {"+", "-"}, {"*", "/", "%"}}

func (c *condReader) next() token {
	t := c.ts[0]
	if t.kind != tEOF {
		c.ts = c.ts[1:]
	}
	return t
}

func (c *condReader) binary(level int) int32 {
	if level == len(condLevels) {
		return c.unary()
	}
	v := c.binary(level + 1)
	for {
		op := ""
		for _, o := range condLevels[level] {
			if c.ts[0].kind == tOp && c.ts[0].text == o {
				op = o
			}
		}
		if op == "" {
			return v
		}
		at := c.next()
		w := c.binary(level + 1)
		is := func(b bool) int32 {
			if b {
				return 1
			}
			return 0
		}
		switch op {
		case "||":
			v = is(v != 0 || w != 0)
		case "&&":
			v = is(v != 0 && w != 0)
		case "|":
			v |= w
		case "^":
			v ^= w
		case "&":
			v &= w
		case "==":
			v = is(v == w)
		case "!=":
			v = is(v != w)
		case "<":
			v = is(v < w)
		case ">":
			v = is(v > w)
		case "<=":
			v = is(v <= w)
		case ">=":
			v = is(v >= w)
		case "<<":
			v <<= uint(w) & 31
		case ">>":
			v >>= uint(w) & 31
		case "+":
			v += w
		case "-":
			v -= w
		case "*":
			v *= w
		default:
			if w == 0 {
				at.fail("division by zero")
			}
			if op == "/" {
				v /= w
			} else {
				v %= w
			}
		}
	}
}

func (c *condReader) unary() int32 {
	if c.depth++; c.depth > maxNested {
		c.ts[0].fail("too many brackets inside each other")
	}
	defer func() { c.depth-- }()
	t := c.next()
	switch {
	case t.kind == tNumber && t.num != kFloat:
		return int32(t.val)
	case t.kind == tName:
		return 0 // a name that isn't defined
	case t.text == "-":
		return -c.unary()
	case t.text == "+":
		return c.unary()
	case t.text == "~":
		return ^c.unary()
	case t.text == "!":
		if c.unary() == 0 {
			return 1
		}
		return 0
	case t.text == "(":
		v := c.binary(0)
		if e := c.next(); e.text != ")" {
			e.fail("a bracket is missing in the condition")
		}
		return v
	}
	t.fail("the condition of this #if can't be read")
	return 0
}
