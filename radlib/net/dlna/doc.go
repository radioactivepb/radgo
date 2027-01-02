// Package dlna finds the media servers and the players of a home network, by
// UPnP with its DLNA additions: a NAS or a program such as MiniDLNA that holds
// films and music, and a TV or speaker that plays what it is told to.
//
// Find asks the network who is there. A Server's folders are read with Browse
// or All and searched with Search. Each Entry has its title, its picture
// (Cover), its length, the addresses of the file (Media, the best first) and of
// its subtitles. media/player/remote plays such an address on this computer:
//
//	found, err := dlna.Find(ctx, nil)
//	...
//	srv := found.Servers[0]
//	page, err := srv.Search(ctx, "", dlna.TitleContains("moon"), 0, 0)
//	...
//	film := page.Entries[0]
//	p, err := remote.Open(ctx, film.Media[0].URL, &remote.Options{Client: srv.Client()})
//	...
//	if len(film.Subtitles) > 0 {
//		s, err := srv.Subtitles(ctx, film.Subtitles[0])
//		if err == nil {
//			p.SetTrack(media.KindSubtitle, p.AddSubtitles(s, "Subtitles", ""))
//		}
//	}
//
// A Renderer plays it there instead: Load, then Play, Pause, Seek, Stop and
// SetVolume. The film goes from the server to the renderer, not through this
// computer. There are no events: ask with Status, about once a second while
// something plays.
//
// # The network is not trusted
//
// Any machine on a network can claim to be a media server. Find only takes a
// description from the machine that answered, and only one on the local
// network. Every address that a device gives (a film, a picture, subtitles,
// where to send commands) must be on that same machine, or it is left out, and
// the client that Client returns goes nowhere else, also not by a redirect.
// Options.AnyHost lifts this for films, pictures and subtitles, never for
// commands. Answers have size, depth and count limits. Titles and names have no
// control characters, but they are still a stranger's text.
//
// A sender on the network can forge the address that an answer to Find comes
// from. Find can so be made to ask any machine on the network for a
// description (one GET, at most 4 of them per machine and 64 in all), and can
// be given so many that real devices are left out.
//
// UPnP has no passwords and no encryption: whoever is on the network can read
// what is listed and played, and can command a renderer.
//
// On macOS 15 and later the user has to allow the program to use the local
// network, or nothing is found.
//
// Only IPv4 is searched. OpenServer and OpenRenderer take the address of a
// device that Find can't see, as across routers.
//
// # Status
//
// Experimental: new in 1.5. It was tried with MiniDLNA 1.3.3 and the renderer
// gmediarender 0.1, not yet with a TV or a NAS.
package dlna
