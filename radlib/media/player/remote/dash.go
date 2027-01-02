package remote

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/dash"
	"git.radon.win/radon/radgo/radlib/media/player"
	"git.radon.win/radon/radgo/radlib/media/subtitle"
	"git.radon.win/radon/radgo/radlib/video/decode"
)

func openDASH(ctx context.Context, rawURL string, o *Options, po *player.Options) (*player.Player, error) {
	var do dash.Options
	if o.DASH != nil {
		do = *o.DASH
	}
	if do.Client == nil {
		do.Client = o.Client
	}
	if do.Header == nil {
		do.Header = o.Header
	}
	// Which pictures can be decoded shows only when a decoder is opened with
	// the setup of one. AV1, VP9 and VP8 always can.
	var refused []string
	if do.Playable == nil {
		do.Playable = func(v dash.Representation) bool {
			if v.Kind == media.KindAudio {
				return hasSound(v.Codecs)
			}
			return !slices.Contains(refused, videoCodec(v.Codecs))
		}
	}
	r, err := dash.Open(ctx, rawURL, &do)
	for err == nil && (o.DASH == nil || o.DASH.Playable == nil) {
		codec := undecodable(r, po, refused)
		if codec == "" {
			break
		}
		r.Close()
		refused = append(refused, codec)
		r, err = dash.Open(ctx, rawURL, &do)
	}
	if err != nil {
		return nil, err
	}
	var d media.Demuxer = r
	if r.Live() {
		d = struct{ media.Demuxer }{r} // it can't seek
	}
	c := &withSubtitles{Reader: r}
	p, err := finish(ctx, c, po, func() (*player.Player, error) { return player.New(d, po) })
	if err == nil && !r.Live() {
		c.loading.Add(1)
		go c.load(p)
	}
	return p, err
}

// maxSubtitles is how many subtitle tracks are loaded.
const maxSubtitles = 64

// withSubtitles adds a stream's subtitles to its player once they have come.
type withSubtitles struct {
	*dash.Reader
	loading sync.WaitGroup
}

// Close ends the requests too. The player calls it without a lock.
func (c *withSubtitles) Close() error {
	err := c.Reader.Close()
	c.loading.Wait()
	return err
}

func (c *withSubtitles) load(p *player.Player) {
	defer c.loading.Done()
	tracks, cues, size := 0, 0, 0 // of all together, as a manifest can list any number
	for i, v := range c.Representations() {
		if v.Kind != media.KindSubtitle {
			continue
		}
		if tracks++; tracks > maxSubtitles || cues > subtitle.DefaultMaxCues || size > subtitle.DefaultMaxBytes {
			return
		}
		s, err := c.Subtitles(context.Background(), i) // Close ends it
		if err != nil {
			continue // of a kind that isn't read, or not there: play without
		}
		cues += len(s.Cues)
		for _, c := range s.Cues {
			size += len(c.Text)
		}
		p.AddLoaded(subtitle.Loaded{
			Script: s, Label: v.Label, Language: v.Language,
			Forced:          slices.Contains(v.Roles, "forced-subtitle") || slices.Contains(v.Roles, "forced_subtitle"),
			HearingImpaired: slices.Contains(v.Roles, "caption"),
		})
	}
}

// undecodable returns the codec of the stream's picture if nothing here decodes
// it and there is another one to try.
func undecodable(r *dash.Reader, po *player.Options, refused []string) string {
	for _, t := range r.Tracks() {
		if t.Kind != media.KindVideo || t.Codec != media.CodecH264 && t.Codec != media.CodecH265 || po.Video == player.Off {
			continue
		}
		other := slices.ContainsFunc(r.Representations(), func(v dash.Representation) bool {
			c := videoCodec(v.Codecs)
			return v.Kind == media.KindVideo && !v.Protected && c != t.Codec && !slices.Contains(refused, c)
		})
		if !other {
			return ""
		}
		d, err := decode.Open(t, po.Decode)
		if err == nil {
			d.Close()
		} else if errors.Is(err, decode.ErrUnsupported) {
			return t.Codec
		}
	}
	return ""
}

// videoCodec returns the name that tracks have for a codec as manifests name it.
func videoCodec(codecs string) string {
	c, _, _ := strings.Cut(codecs, ".")
	switch c {
	case "avc1", "avc3":
		return media.CodecH264
	case "hvc1", "hev1":
		return media.CodecH265
	}
	return c
}

// hasSound reports whether the player decodes a sound, as manifests name it.
func hasSound(codecs string) bool {
	c := strings.ToLower(strings.TrimSpace(codecs))
	switch c {
	case "", "opus", "vorbis", "flac", "alac", "mp3", "ac-3", "ec-3", "mp4a", "mp4a.40.2", "mp4a.40.02", "mp4a.40.5", "mp4a.40.05", "mp4a.40.29",
		"mp4a.67", "mp4a.69", "mp4a.6b", "mp4a.a5", "mp4a.a6", "mp4a.40.34":
		return true
	}
	return false
}
