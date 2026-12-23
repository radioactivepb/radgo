package wincom

import "testing"

func TestObjTable(t *testing.T) {
	var tab objTable
	itf := &Interface{}
	tab.add(0x1000, itf, "a")
	if n := tab.addRef(0x1000); n != 2 {
		t.Errorf("addRef = %d, want 2", n)
	}
	if n := tab.addRef(0x2000); n != 0 {
		t.Errorf("addRef of an unknown object = %d, want 0", n)
	}
	if e := tab.lookup(0x1000); e == nil || e.state != "a" || e.itf != itf {
		t.Errorf("lookup = %+v", e)
	}
	if n, free := tab.release(0x1000); n != 1 || free {
		t.Errorf("release = %d, %v; want 1, false", n, free)
	}
	if n, free := tab.release(0x1000); n != 0 || !free {
		t.Errorf("last release = %d, %v; want 0, true", n, free)
	}
	if n, free := tab.release(0x1000); n != 0 || free {
		t.Errorf("release after free = %d, %v; want 0, false", n, free)
	}
	if tab.lookup(0x1000) != nil || tab.len() != 0 {
		t.Error("object still known after its last release")
	}
}
