// Package player plays video and sound files: it reads the container, decodes
// picture and sound, plays the sound and says which picture belongs to it.
//
//	p, err := player.OpenFile("film.mkv", nil)
//	if err != nil { ... }
//	defer p.Close()
//	p.Play()
//	err = p.Wait(ctx) // until the end
//
// That is all it takes to hear a file. To see it, give the Player to a
// videoview.View of radui/widget/videoview. A program that draws by itself asks
// for the picture to show at each frame of the display:
//
//	if f := p.Frame(); f != nil {
//		f.Draw(canvas, rect)
//		f.Release()
//	}
//
// # Keeping time
//
// The picture follows the sound, as it is heard: ears notice a gap that eyes
// don't. Without sound, or without a device to play it on, the computer's
// clock counts. Frame gives the newest picture whose time has come; those it
// passes by are dropped and not shown late. If the computer can't decode fast
// enough, the Player leaves out what is left up to the next key frame, and the
// sound goes on without a break.
//
// Frames of interlaced video, as of television and DVDs, have two pictures. Frame
// gives one after the other, so 25 frames a second are shown as 50 pictures; see
// Options.HalfRate.
//
// A few pictures are decoded ahead, and about two seconds of the file are read
// ahead, so memory doesn't grow with the length of a file.
//
// The times in the file count, not the number of sound samples: the clocks of a
// camera's picture and sound can be seconds apart after some hours.
//
// When the sound device goes away, a video plays on in silence and has its sound
// back as soon as there is a device. Without a picture the state is Failed, and
// Play goes on from there.
//
// # Streams
//
// A demuxer that has the methods Window, Begin and Interrupt of media/dash's
// Reader, as media/hls's has too, can be a live stream: it begins in the
// middle, its Duration is 0, and Window says from when to when Seek can go.
// After a pause so long that the server doesn't have the place any more, the
// Player goes on with the oldest moment that there is. Where a stream changes
// its formats, and says so with a *media.FormatChange, the Player takes other
// decoders.
//
// # One file after another
//
// SetNext joins the sound of two files without a gap, as an album needs it. What
// an encoder has added at the start and the end is left out where the file says
// how much that is; AAC in .aac files and transport streams doesn't.
//
// # What it plays
//
// Containers: MP4 and MOV, Matroska and WebM, MPEG transport and program streams
// (.ts, .mpg, .vob), AVI, FLV and Ogg with Theora. Sound in them, or in files of
// its own (also Ogg, WAVE, AIFF, CAF and WavPack): AAC, AC-3 and E-AC-3, MP3,
// MP2, Opus, Vorbis, Speex, FLAC, Apple Lossless, WavPack, ADPCM, A-law and
// mu-law and uncompressed samples, but not DTS and Dolby TrueHD. Video is what
// video/decode takes on this computer. A file with a track that can't be
// played plays without it, and Stats says why.
//
// Subtitles that are text are what Cues gives. Those that are pictures, from
// Blu-ray discs (PGS) and DVDs (VobSub), are what Pictures gives. A View draws
// both. They can be in the file or in one beside it, which AddLoaded adds.
//
// Closed captions and teletext subtitles of television are text too. The
// teletext and caption tracks of a file are among Tracks from the start.
// Captions inside the pictures get a track, named CC1 or Service 1 and so on,
// when they first say something, and Watch tells of it.
//
// A file or stream on a web server is opened by package media/player/remote.
// What is read from anywhere else goes to Open, or to New as a demuxer.
//
// # Calls
//
// All methods may be called from any goroutine. Play, Pause, Seek and the
// other methods that change something return at once, and the change follows a
// moment later. A new Seek takes the place of one that isn't done, so a seek
// bar can call it for each move of the pointer. Watch tells when something has
// changed.
//
// # Status
//
// Experimental: new in 1.3.
package player
