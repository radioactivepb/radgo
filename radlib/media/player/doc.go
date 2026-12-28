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
// A few pictures are decoded ahead, and about two seconds of the file are read
// ahead, so memory doesn't grow with the length of a file.
//
// # What it plays
//
// Containers: MP4 and MOV, Matroska and WebM, MPEG transport streams and AVI.
// Sound in them, or in files of its own (also Ogg, WAVE, AIFF and CAF): AAC,
// AC-3 and E-AC-3, MP3, Opus, Vorbis, FLAC, Apple Lossless and uncompressed
// samples, but not DTS and Dolby TrueHD. Video is what video/decode takes on this computer. A file with a
// track that can't be played plays without it, and Stats says why.
//
// Subtitles that are text, in the file or in one beside it (AddSubtitles), are
// what Cues gives. Those that are pictures, from Blu-ray discs (PGS) and DVDs
// (VobSub), are what Pictures gives. A View draws both.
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
