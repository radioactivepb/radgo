package main

import (
	"regexp"
	"testing"
)

func TestSteps(t *testing.T) {
	steps, err := parse(stepsText)
	if err != nil || len(steps) != 25 {
		t.Fatal(len(steps), err)
	}
	for _, s := range steps {
		if _, err := regexp.Compile("(?i)" + s.want); err != nil {
			t.Error(err)
		}
	}
	for i, said := range map[int]string{0: "Save file, button", 2: "checked", 11: "hidden", 19: "The answer is forty two."} {
		if ok, _ := regexp.MatchString("(?i)"+steps[i].want, said); ok == steps[i].not {
			t.Error(i, said)
		}
	}
	if ok, _ := regexp.MatchString("(?i)"+steps[11].want, "z"); !ok {
		t.Error("a password letter is not noticed")
	}
}
