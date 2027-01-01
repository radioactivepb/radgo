package main

import (
	"errors"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/internal/platforms"
)

func TestCheckRunsEveryStepAfterAFailure(t *testing.T) {
	var ran []string
	ok := check(platforms.All, []string{"./x"}, func(p platforms.Platform, args []string) error {
		ran = append(ran, p.String()+" "+strings.Join(args, " "))
		if len(ran) == 1 {
			return errors.New("boom")
		}
		return nil
	})
	if ok {
		t.Error("check = true after a failed build")
	}
	if want := 2 * len(platforms.All); len(ran) != want {
		t.Fatalf("ran %d steps, want %d", len(ran), want)
	}
	if last := ran[len(ran)-1]; last != "windows/386 vet ./x" {
		t.Errorf("last step %q", last)
	}
}
