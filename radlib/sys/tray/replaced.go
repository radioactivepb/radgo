//go:build unix

package tray

// replacedKept is how many replaced menus keep their items. A choice can
// only come from a menu the user still has in front of them, or has just
// left, so a few dozen SetMenu calls back is far enough.
const replacedKept = 32

// replaced keeps the items of the menus SetMenu replaced, by the ID each
// had, so that a choice made in one of them still finds the item the user
// saw (#390). An ID is never given out twice, so it finds no other item.
type replaced[K comparable, V any] struct {
	menus []map[K]V // newest last
}

// add keeps the items of a menu that is being replaced.
func (r *replaced[K, V]) add(menu map[K]V) {
	if len(menu) == 0 {
		return
	}
	if len(r.menus) == replacedKept {
		copy(r.menus, r.menus[1:])
		r.menus = r.menus[:replacedKept-1]
	}
	r.menus = append(r.menus, menu)
}

// find returns the item with the ID id in a replaced menu.
func (r *replaced[K, V]) find(id K) (V, bool) {
	for i := len(r.menus) - 1; i >= 0; i-- {
		if v, ok := r.menus[i][id]; ok {
			return v, true
		}
	}
	var none V
	return none, false
}
