# Walks the test app with pyatspi (libatspi, as Orca uses) and prints
# what it sees; atspi_linux_test.go compares the output.
import sys
import pyatspi

desk = pyatspi.Registry.getDesktop(0)
apps = [desk.getChildAtIndex(i) for i in range(desk.childCount)]
app = [a for a in apps if a is not None and a.name == "pyatspi test"][0]

# Newer at-spi2 (Fedora 45) names ROLE_PUSH_BUTTON "button" where older
# releases say "push button"; the role is the same, so name it by value.
ROLE_NAMES = {pyatspi.ROLE_PUSH_BUTTON: "push button"}

def role_name(o):
    return ROLE_NAMES.get(o.getRole(), o.getRoleName())

def walk(o, depth):
    line = "  " * depth + role_name(o) + " " + repr(o.name)
    if o.getRole() != pyatspi.ROLE_APPLICATION:
        e = o.queryComponent().getExtents(pyatspi.WINDOW_COORDS)
        line += " %d,%d,%d,%d" % (e.x, e.y, e.width, e.height)
        st = o.getState()
        for s in (pyatspi.STATE_FOCUSED, pyatspi.STATE_ACTIVE, pyatspi.STATE_EDITABLE, pyatspi.STATE_IS_DEFAULT):
            if st.contains(s):
                line += " " + pyatspi.stateToString(s)
    print(line)
    for i in range(o.childCount):
        walk(o.getChildAtIndex(i), depth + 1)

walk(app, 0)
win = app.getChildAtIndex(0)
button, field, slider = win.getChildAtIndex(0), win.getChildAtIndex(1), win.getChildAtIndex(2)
a = button.queryAction()
print("action", a.getName(0), a.doAction(0))
t = field.queryText()
print("text", repr(t.getText(0, -1)), t.characterCount, t.caretOffset)
print("word", t.getTextAtOffset(8, pyatspi.TEXT_BOUNDARY_WORD_START))
field.queryEditableText().setTextContents("new")
v = slider.queryValue()
print("value", v.minimumValue, v.currentValue, v.maximumValue)
v.currentValue = 6.0
print("parent", field.parent.name, field.getIndexInParent())
print("at", win.queryComponent().getAccessibleAtPoint(20, 60, pyatspi.WINDOW_COORDS).name)
sys.stdout.flush()
