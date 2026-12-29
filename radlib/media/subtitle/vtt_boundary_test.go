package subtitle

import "testing"

func TestAdjacentWebVTTCues(t *testing.T) {
	for _, header := range []string{"WEBVTT\n", "WEBVTT\n\n"} {
		for _, text := range []string{"", "first\n"} {
			s := parse(t, header+"00:01.000 --> 00:02.000\n"+text+"00:03.000 --> 00:04.000\nsecond\n")
			if len(s.Cues) == 0 || (text != "" && (len(s.Cues) != 2 || s.Cues[0].Text != "first")) {
				t.Errorf("header %q, text %q: %#v", header, text, s.Cues)
				continue
			}
			last := s.Cues[len(s.Cues)-1]
			if last.Start != 3000*ms || last.Text != "second" {
				t.Errorf("header %q, text %q: %#v", header, text, s.Cues)
			}
		}
	}
}
