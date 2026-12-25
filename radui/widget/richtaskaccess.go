package widget

import (
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
)

// axTask is a checklist item: the offset of the line break before it (-1
// for the first paragraph), its node's key and its paragraph. Typing in
// an item leaves that line break where it is, and typing above moves it
// with the item, so the item keeps its node.
type axTask struct{ at, key, para int }

// shiftTasks moves the items for an edit of text[a:b] into n bytes. An
// item whose line break was replaced is forgotten.
func (ax *richAccess) shiftTasks(a, b, n int) {
	out := ax.tasks[:0]
	for _, k := range ax.tasks {
		switch {
		case k.at >= b:
			k.at += n - (b - a)
		case k.at >= a:
			continue
		}
		out = append(out, k)
	}
	ax.tasks = out
}

// buildTasks finds the checklist items, keeping the keys of those known.
func (e *RichEditor) buildTasks() {
	ax := &e.ax
	var out []axTask
	t := e.area.ed.text
	for p, a := 0, 0; p < len(e.doc.paras); p++ {
		if f := e.doc.paras[p]; f.Kind == BlockItem && f.Task {
			k := axTask{at: a - 1, para: p}
			i, ok := slices.BinarySearchFunc(ax.tasks, k.at, func(k axTask, at int) int { return k.at - at })
			if ok {
				k.key = ax.tasks[i].key
			} else {
				k.key = ax.next
				ax.next++
			}
			out = append(out, k)
		}
		if i := strings.IndexByte(t[a:], '\n'); i >= 0 {
			a += i + 1
		} else {
			a = len(t)
		}
	}
	ax.tasks = out
}

// accessTask adds the checkbox node of item k, named after its text.
func (e *RichEditor) accessTask(c *AccessContext, k axTask) {
	f := e.doc.paras[k.para]
	a, b := e.bounds(k.para)
	var box gfx.Rect
	ed := &e.area.ed
	if l := ed.lay; e.Theme() != nil && !e.area.rect.Empty() && ed.layOK && l != nil && ed.layText == ed.text &&
		k.para < len(l.paras) && len(l.paras[k.para].lay.Lines) > 0 {
		x, y := e.area.textOrigin()
		box = e.taskBox(f, l.paras[k.para], x, y, e.area.textWidth())
	}
	v := c.Virtual(k.key, box)
	v.Role = a11y.RoleCheckBox
	v.Name = strings.TrimSpace(strings.ReplaceAll(e.doc.plainText(ed.text, a, b), "\n", " "))
	if v.Name == "" {
		v.Name = stringsOf(e).Done
	}
	v.States |= a11y.Checkable
	if f.Checked {
		v.States |= a11y.Checked
	}
	if !e.ReadOnly() {
		v.Actions = []a11y.Action{a11y.Click}
	}
}

// accessTick carries out a request on the checkbox node key, and reports
// whether key is one.
func (e *RichEditor) accessTick(key int, r a11y.Request) (done, isTask bool) {
	e.buildAccess()
	for _, k := range e.ax.tasks {
		if k.key != key {
			continue
		}
		if r.Kind != a11y.DoAction || r.Action != a11y.Click || e.ReadOnly() {
			return false, true
		}
		e.toggleTask(k.para)
		return true, true
	}
	return false, false
}

// toggleTask ticks or unticks checklist item p, as one undo step.
func (e *RichEditor) toggleTask(p int) {
	before := e.doc.state()
	e.doc.setParas(e.Text(), p, p, func(f *ParagraphFormat) { f.Checked = !f.Checked })
	e.area.ed.stateStep(before)
}
