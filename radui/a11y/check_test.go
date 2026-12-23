package a11y

import (
	"reflect"
	"strings"
	"testing"
)

func TestCheckUnlabeled(t *testing.T) {
	tr := &Tree{Root: 1, Nodes: map[uint64]*Node{
		1:  {ID: 1, Role: RoleWindow, Children: []uint64{2, 3, 4, 5, 6, 7, 8}},
		2:  {ID: 2, Role: RoleButton, Name: "OK"},
		3:  {ID: 3, Role: RoleButton},                 // icon button without a label
		4:  {ID: 4, Role: RoleTextField, Name: " \t"}, // space is no name
		5:  {ID: 5, Role: RoleLabel},                  // not a control
		6:  {ID: 6, Role: RoleList, Children: []uint64{9, 10}},
		7:  {ID: 7, Role: RoleSplitPane},                       // not checked
		8:  {ID: 8, Role: RoleCheckBox, Children: []uint64{1}}, // a cycle back to the root
		9:  {ID: 9, Role: RoleListItem, Children: []uint64{11}},
		10: {ID: 10, Role: RoleListItem, Children: []uint64{12}},
		11: {ID: 11, Role: RoleGroup, Children: []uint64{13}},
		12: {ID: 12, Role: RoleImage},
		13: {ID: 13, Role: RoleLabel, Name: "Row one"},
		99: {ID: 99, Role: RoleButton}, // not reachable
	}}
	got := Check(tr)
	want := []Problem{
		{Node: 3, Role: RoleButton, Text: "button has no name"},
		{Node: 4, Role: RoleTextField, Text: "text field has no name"},
		{Node: 10, Role: RoleListItem, Text: "list item has no name"},
		{Node: 8, Role: RoleCheckBox, Text: "check box has no name"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Check\n got %v\nwant %v", got, want)
	}
	if s := got[0].String(); s != "node 0x3: button has no name" {
		t.Errorf("String %q", s)
	}
	if Check(nil) != nil || Check(&Tree{Root: 1}) != nil {
		t.Error("empty trees have problems")
	}
}

func TestAnnounceText(t *testing.T) {
	for in, want := range map[string]string{
		"":               "",
		"  \n ":          "",
		" Saved ":        "Saved",
		"3 files copied": "3 files copied",
	} {
		if got := announceText(in); got != want {
			t.Errorf("announceText(%q) = %q, want %q", in, got, want)
		}
	}
	long := strings.Repeat("é", maxAnnounce) // 2 bytes each
	got := announceText(long)
	if len(got) > maxAnnounce || len(got) < maxAnnounce-1 || !strings.HasPrefix(long, got) {
		t.Errorf("long text cut to %d bytes", len(got))
	}
	if got := announceText(strings.Repeat("a", maxAnnounce) + "b"); len(got) != maxAnnounce {
		t.Errorf("ascii cut to %d bytes", len(got))
	}
}

func TestInvalidHelp(t *testing.T) {
	if got := invalidHelp(""); got != "invalid entry" {
		t.Errorf("%q", got)
	}
	if got := invalidHelp("Your email address"); got != "Your email address, invalid entry" {
		t.Errorf("%q", got)
	}
}

func FuzzAnnounceText(f *testing.F) {
	f.Add(" hello ")
	f.Add(strings.Repeat("\u00e9", 600))
	f.Fuzz(func(t *testing.T, s string) {
		got := announceText(s)
		if len(got) > maxAnnounce || got != strings.TrimSpace(got) {
			t.Fatalf("announceText(%q) = %q", s, got)
		}
	})
}
