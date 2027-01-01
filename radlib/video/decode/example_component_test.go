package decode_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video/decode"
)

// An app that lets its user turn components on and off.
func ExampleComponents() {
	settings := map[string]bool{} // kept by the app: component IDs that are on

	// The page with the settings. The text of c.License goes to the page with
	// the app's licences.
	for _, c := range decode.Components() {
		label := "Use " + c.Name + " where nothing else decodes the video"
		state := "installed"
		if err := c.Check(); err != nil {
			state = err.Error() // says what to install
		}
		fmt.Println(label, settings[c.ID], c.Credit, state)
	}

	// Opening a video.
	var track media.Track // from a demuxer
	d, err := decode.Open(track, &decode.Options{
		Allow: func(id string) bool { return settings[id] },
	})
	if err != nil {
		return // the error says if a component could do it
	}
	defer d.Close()
}
