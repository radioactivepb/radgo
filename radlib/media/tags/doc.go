// Package tags reads and writes the metadata of audio files: title,
// artist, album, track and disc numbers, date, genre, ReplayGain,
// duration and cover art.
//
// Read sniffs the container and reads every tag it carries:
//
//   - MP3: ID3v2.2, ID3v2.3 and ID3v2.4 at the start, APEv2 and ID3v1
//     (with Lyrics3v2 skipped) at the end; duration from the Xing, Info
//     or VBRI header, or from the bit rate of a constant bit rate file.
//   - FLAC: Vorbis comments and PICTURE blocks; duration from STREAMINFO.
//     An ID3v2 tag before "fLaC" is read too.
//   - Ogg Vorbis, Opus and FLAC (the first audio stream of the file):
//     Vorbis comments, METADATA_BLOCK_PICTURE and the legacy COVERART;
//     duration from the last granule position.
//   - MP4 and M4A: iTunes "ilst" items under moov/udta/meta, freeform
//     "----" items and "covr" pictures; duration from mvhd.
//   - Matroska and WebM: Tags (SimpleTag, nested ones flattened) and image
//     attachments; duration from Info.
//   - Other files that end in an APEv2 or ID3v1 tag (Monkey's Audio,
//     WavPack, Musepack): those tags, with no duration.
//
// The result is one Tags summary. When a file has several tags, as an
// MP3 with ID3v2 and ID3v1, each field comes from the best tag that has
// it (ID3v2, then APEv2, then ID3v1); Sources lists the tags found and
// Fields keeps every raw value, so names the summary does not cover
// (MusicBrainz IDs, lyrics, ISRC) are still reachable.
//
// # Quick start
//
//	t, err := tags.ReadFile("song.mp3", nil)
//	if err != nil {
//		return err
//	}
//	fmt.Println(t.Artist, "-", t.Title, t.Duration)
//	if c := t.Cover(); c != nil {
//		os.WriteFile("cover.jpg", c.Data, 0o644)
//	}
//
// # Writing
//
// WriteFile and Write store a Tags back into MP3 files (ID3v2, plus any
// APEv2 and ID3v1 tags already there), FLAC files (Vorbis comments and
// PICTURE blocks), Ogg Vorbis, Opus and FLAC files (the comment header),
// MP4 and M4A files (ilst items) and files that carry only ID3v2 or
// APEv2 tags. The usual pattern is read, change, write:
//
//	t, err := tags.ReadFile("song.flac", &tags.Options{SkipPictures: true})
//	if err != nil {
//		return err
//	}
//	t.Title = "New title"
//	err = tags.WriteFile("song.flac", t, &tags.WriteOptions{KeepPictures: true})
//
// The summary fields are what is written: reading the file back gives
// them again. Raw values in Fields that the summary does not cover
// (MusicBrainz IDs, lyrics) are kept, as are ID3v2 frames, FLAC blocks,
// MP4 items and APEv2 items the package does not read. A tag that still
// fits in the space of the old one and its padding is rewritten in
// place; otherwise WriteFile writes a new copy of the file with
// sys/atomicfile. The audio is never changed: Ogg pages after the
// headers only get new sequence numbers and checksums when the header
// takes more or fewer pages, and MP4 chunk offsets move with the media
// data.
//
// Two details of the in-place path: when the MP4 tags outgrow their
// space but a free box right after moov can take up the difference,
// the whole moov box (which also indexes the media data) is rewritten
// in place with the free box shortened, so a crash during that write
// can leave the file unplayable, not just its tags damaged; use
// WriteOptions.Atomic where that matters. In an OpusTags header, binary
// data after the comments is kept when its first byte has the low bit
// set (RFC 7845 section 5.2) and dropped otherwise, as padding is.
//
// # Untrusted input
//
// Files are untrusted. Read loads only tag data, never audio, and counts
// every byte it loads (and every byte zlib-compressed ID3v2 frames and
// base64 pictures decode to) against Options.MaxBytes; Options.MaxFields
// and Options.MaxPictures bound the counts, and nesting (Matroska
// SimpleTag, MP4 boxes) has a fixed depth. Over a limit Read returns
// ErrTooLarge. A damaged tag or frame that cannot be parsed is skipped,
// so one bad frame does not hide the rest; a file whose container cannot
// be parsed at all gives ErrFormat.
//
// # Not supported
//
// Writing tags to Matroska files and fragmented MP4 files; ID3v2 tags
// appended at the end of a file (ID3v2.4 footer), encrypted ID3v2
// frames and compressed ID3v2.2 tags (skipped);
// RIFF WAVE and AIFF files; QuickTime "©xyz" user data outside ilst;
// Matroska tags of chapters, editions or attachments (only whole-file,
// album and track level tags are read); ReplayGain in the LAME header or
// the ID3v2 RVA2 frame. Opus R128_TRACK_GAIN and R128_ALBUM_GAIN are
// converted to ReplayGain (+5 dB) when no REPLAYGAIN_ value is present,
// and Write converts a changed gain back (see Write); the Opus header's
// output gain is not applied either way.
//
// # Status
//
// Experimental: new in 0.3. Checked against files written by FFmpeg 6.1
// (ID3v2.3, ID3v2.4, ID3v1, FLAC, Ogg Vorbis, Opus, M4A and Matroska,
// with covers) and against ffprobe's tags and durations; APEv2 and
// ID3v2.2 only against hand-built tags from their specifications.
// Writing is checked by reading the result back with this package (and
// fuzzed); Ogg and MP4 files it writes were also decoded with FFmpeg
// 6.1 to the same audio and their tags read with ffprobe; files it
// writes have not yet been checked with other taggers or players, and
// WriteFile's atomic replace runs in tests on GitHub's Windows machines
// but has not been tried on a real one. The API may still change.
package tags
