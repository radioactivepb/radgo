package volume_test

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/volume"
)

// A downloader checks for room before it starts.
func ExampleSpaceOf() {
	const size = 4 << 30 // a 4 GiB download
	sp, err := volume.SpaceOf("/home")
	if err != nil {
		log.Fatal(err)
	}
	if sp.Available < size {
		fmt.Printf("not enough space: %d MiB free, %d MiB needed\n", sp.Available>>20, size>>20)
	}
}

// A file manager's sidebar lists the user's volumes.
func ExampleList() {
	vols, err := volume.List()
	if err != nil {
		log.Fatal(err)
	}
	for _, v := range vols {
		if v.System {
			continue
		}
		name := v.Label
		if name == "" {
			name = v.MountPoint
		}
		fmt.Printf("%s (%s) removable=%v network=%v\n", name, v.Type, v.Removable, v.Network)
	}
}

// A media-import tool offers to import from each memory card or USB
// drive the user plugs in, and ejects it afterwards.
func ExampleWatch() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	events, err := volume.Watch(ctx, 0)
	if err != nil {
		log.Fatal(err)
	}
	for ev := range events {
		if ev.Kind != volume.Added || !ev.Volume.Removable {
			continue
		}
		fmt.Println("import photos from", ev.Volume.MountPoint)
		err := volume.Eject(ctx, ev.Volume.Device, nil)
		switch {
		case errors.Is(err, volume.ErrBusy):
			fmt.Println("a program still has files open on it")
		case err != nil:
			fmt.Println(err)
		}
	}
}

func ExampleEventKind_String() {
	fmt.Println(volume.Added, volume.Removed, volume.Changed)
	// Output: added removed changed
}
