package yaml

// maxDepth bounds the nesting of collections, so hostile input cannot
// exhaust the stack.
const maxDepth = 1000

// parseEvents runs the parser over src and returns its events.
func parseEvents(src []byte) (evs []event, err error) {
	rs, err := decodeInput(src)
	if err != nil {
		return nil, err
	}
	p := newParser(rs)
	defer func() {
		if r := recover(); r != nil {
			se, ok := r.(*SyntaxError)
			if !ok {
				panic(r)
			}
			err = se
		}
	}()
	for {
		e := p.next()
		if e.typ == eNone {
			return evs, nil
		}
		evs = append(evs, e)
	}
}
