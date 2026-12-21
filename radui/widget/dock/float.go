package dock

import "git.radon.win/radon/radgo/radui/widget"

// Floating panels come in a later part; until then panels stay docked.

// floatItem returns the group menu's Float or Dock item for panel id.
func (d *Dock) floatItem(id string) []*widget.MenuItem { return nil }

// dragEnded handles the end of a drag of panels: a drop outside every
// window would float them.
func (d *Dock) dragEnded(dr *widget.Drag, it *dragItems) {}
