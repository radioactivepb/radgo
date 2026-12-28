package nowplaying

// Portable parts of the macOS backend (darwin.go), so they can be
// tested on every platform.

import (
	"context"
	"io"
	"maps"
	"math"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// MPRemoteCommandHandlerStatus values.
const (
	mpStatusSuccess = 0
	mpStatusFailed  = 200 // CommandFailed
)

// MPNowPlayingPlaybackState values.
const (
	mpStatePlaying = 1
	mpStatePaused  = 2
	mpStateStopped = 3
)

func toMPState(s Status) uintptr {
	switch s {
	case Playing:
		return mpStatePlaying
	case Paused:
		return mpStatePaused
	}
	return mpStateStopped
}

// MPNowPlayingInfoMediaType values.
const (
	mpMediaAudio = 1
	mpMediaVideo = 2
)

func toMPMediaType(k Kind) uintptr {
	if k == Video {
		return mpMediaVideo
	}
	return mpMediaAudio
}

// MPRepeatType (Off 0, One 1, All 2) has LoopNone, LoopTrack and
// LoopPlaylist's values; an unknown one is not valid and is dropped.
func toMPRepeat(l Loop) uintptr  { return uintptr(l) }
func fromMPRepeat(t int64) Loop  { return Loop(t) }
func fromMPShuffle(t int64) bool { return t != 0 }

// toMPShuffle returns MPShuffleType Off (0) or Items (1).
func toMPShuffle(on bool) uintptr {
	if on {
		return 1
	}
	return 0
}

// secondsDuration returns a time in seconds (an NSTimeInterval from the
// system) as a Duration, and false for NaN, infinite or negative values
// and ones past a Duration's range.
func secondsDuration(s float64) (time.Duration, bool) {
	if math.IsNaN(s) || s < 0 || s > float64(math.MaxInt64)/1e9 {
		return 0, false
	}
	return time.Duration(s * 1e9), true
}

// durationSeconds returns d in seconds, for NSNumber values.
func durationSeconds(d time.Duration) float64 { return d.Seconds() }

// localArtPath returns the path of a file:// art URL on this machine
// (host empty or localhost), or "".
func localArtPath(u string) string {
	p, err := url.Parse(u)
	if err != nil || !strings.EqualFold(p.Scheme, "file") || (p.Host != "" && !strings.EqualFold(p.Host, "localhost")) {
		return ""
	}
	if !strings.HasPrefix(p.Path, "/") || strings.ContainsRune(p.Path, 0) {
		return ""
	}
	return p.Path
}

// artFetchTimeout bounds the download of an http(s) cover.
const artFetchTimeout = 15 * time.Second

// fetchArt downloads an http or https cover of at most
// DefaultMaxArtBytes, sending header, or returns nil. Redirects to other
// schemes are refused.
func fetchArt(ctx context.Context, u string, header http.Header) []byte {
	ctx, cancel := context.WithTimeout(ctx, artFetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil || (req.URL.Scheme != "http" && req.URL.Scheme != "https") {
		return nil
	}
	maps.Copy(req.Header, header)
	c := &http.Client{CheckRedirect: func(r *http.Request, via []*http.Request) error {
		// No other scheme, and no step down from https to http.
		if len(via) >= 5 || (r.URL.Scheme != "http" && r.URL.Scheme != "https") ||
			(via[0].URL.Scheme == "https" && r.URL.Scheme != "https") {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	resp, err := c.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, DefaultMaxArtBytes+1))
	if err != nil {
		return nil
	}
	return usableArt(data)
}

// artReadTimeout bounds the reading of a cover file, which runs while
// the Session's state lock is held.
const artReadTimeout = 5 * time.Second

// readArtFile reads a regular cover file of at most DefaultMaxArtBytes,
// or returns nil. A named pipe or device is refused, and a read that
// takes longer than artReadTimeout (a stalled network volume) is given
// up: its goroutine ends when the system call does.
func readArtFile(path string) []byte {
	res := make(chan []byte, 1)
	go func() { res <- readRegular(path) }()
	select {
	case data := <-res:
		return data
	case <-time.After(artReadTimeout):
		return nil
	}
}

func readRegular(path string) []byte {
	if fi, err := os.Stat(path); err != nil || !fi.Mode().IsRegular() || fi.Size() > DefaultMaxArtBytes {
		return nil
	}
	f, err := os.OpenFile(path, artOpenFlags, 0)
	if err != nil {
		return nil
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return nil // replaced between the two looks
	}
	data, err := io.ReadAll(io.LimitReader(f, DefaultMaxArtBytes+1))
	if err != nil {
		return nil
	}
	return usableArt(data)
}

// artIsFile reports whether u is a file:// URL.
func artIsFile(u string) bool {
	return len(u) >= 7 && strings.EqualFold(u[:7], "file://")
}
