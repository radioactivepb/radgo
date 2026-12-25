// Package filesync keeps two folders in step, in both directions: what is
// new, changed, renamed or deleted in one is brought to the other. It
// remembers what the folders had in common after the last sync, so it can
// tell a file that was deleted on one side from one that is new on the
// other, and a change on one side from a change on both.
//
// It is made for people's documents and photos, so losing nothing comes
// before everything else:
//
//   - A file is replaced or deleted only after it was moved aside, read
//     again, and found to be what both sides had at the last sync.
//   - Replaced and deleted versions are kept for 30 days (Options.KeepOld)
//     in a folder ".filesync-old" on their side. A clock that is wrong for a
//     while does not make them go early.
//   - A file changed on both sides is kept in both versions. Folder A's
//     keeps the name, B's becomes "name (conflict 2026-12-22).txt", and both
//     go to both sides. A change beats a deletion.
//   - A file counts as deleted only when that is certain. What cannot be
//     read is left alone on both sides and reported.
//   - A sync that would delete or replace many files, or whose one folder has
//     become empty or is not the one that the last sync left, stops before it
//     changes anything (DeleteError).
//   - Clocks never decide which version wins. They may be wrong.
//   - A sync that was interrupted, by a crash or a power cut too, is made
//     good by the next one.
//   - A copy gets its name only once it is on disk as a whole. A file that
//     the disk has no room for is reported (ErrDiskFull), and the others are
//     synced.
//
// # Quick start
//
//	a, err := filesync.Dir("/home/ann/Documents", nil)
//	if err != nil {
//		return err
//	}
//	// stickID is something read from the drive itself, such as its volume
//	// ID or a file the app once put there: never a fixed name for whatever
//	// is mounted at the path (see DirOptions.ID).
//	b, err := filesync.Dir("/media/usb/Documents", &filesync.DirOptions{ID: stickID})
//	if err != nil {
//		return err
//	}
//	// One state file per pair, outside both folders.
//	s, err := filesync.New(a, b, "/home/ann/.local/state/myapp/usb.sync", nil)
//	if err != nil {
//		return err
//	}
//	defer s.Close()
//	res, err := s.Sync(ctx)
//	if err != nil && !errors.Is(err, filesync.ErrIncomplete) {
//		return err
//	}
//	for _, p := range res.Failed {
//		log.Print(p) // tried again by the next Sync
//	}
//
// Sync is Plan followed by Apply. An app that wants to show what is about to
// happen calls the two itself: a Plan writes nothing, and Apply does no more
// than the plan says. When something has changed in between, that path is
// left for the next sync.
//
// Sync runs once. To sync all the time, call it from a timer and after
// events of sys/fswatch.
//
// # Deletions
//
// By default a sync may delete a tenth of the files the folders shared, but at
// least 10 and at most 100; Options.MaxDeletes changes that. Files that were
// only moved do not count, also when a sync of the move was interrupted. When
// the limit is passed, or when a folder is empty, or lacks 3 or more files and
// has none of the others as they were, as when a drive is not mounted, Sync and
// Apply return a *DeleteError. A drive mounted somewhere below the top is
// guarded only by the limit: sync it as a pair of its own. Replacements have a
// limit too, a much higher one (Options.MaxReplaces): half of the files, for
// when a program has damaged or emptied them.
//
// Each sync that changes something leaves a new marker at the top of both
// folders, a small file ".filesync-<pair>-m<number>". If a folder does not have
// the last one, it is another folder or an older copy, as with a second drive
// at the same path or after a backup was restored. Then a single file that would
// be deleted or replaced on the other side because of it is enough for a
// *DeleteError; a sync that only adds files goes on. A folder that never could
// have a marker, as it is only for reading, is not checked. If the marker cannot
// be written for another reason, such as a full disk, the user is asked again
// until it can. The markers of a state file that was deleted stay, and can be
// deleted by hand.
//
// Ask the user, then:
//
//	p, err := s.Plan(ctx)
//	... // show p.Actions
//	p.AllowDeletes = true
//	res, err := s.Apply(ctx, p)
//
// The old copy of a moved file goes only once the file is at its new place. If
// it cannot be read or copied there, the old copy stays; Result.Failed has the
// new place, or the old one with ErrKept, or both. The old copy does go when
// the new place is one that is not synced, such as an ignored folder or a name
// that the other side cannot hold; when it is in the way of the new one, as
// when a file "x" was moved to "x/x"; and when the new place is in a folder
// that cannot be listed. In the last case it stays if there are no old versions
// (Options.KeepOld), unless another file was saved under the old name.
//
// The old versions in ".filesync-old" are removed after Options.KeepOld by a
// later sync. The time is counted from sync to sync, and one pause counts for a
// third of KeepOld at most, because the clock may have been wrong before or
// after it. So whoever syncs rarely keeps old versions, and the space they
// take, for longer. A sync removes only those: it knows from the state file which files it
// put there, and leaves any other file, and any that was changed. For a day
// after a file was replaced or deleted, a sync also looks whether a program
// that still had it open went on writing to it. What it wrote comes back as a
// conflict copy. Not so if the sync was killed, or the power failed, just after
// it put the old version away: what was written stays in ".filesync-old" then,
// and no later sync removes it.
//
// # What is synced
//
// Files with their content, modification time and, for new files, their
// permissions, and folders, empty ones too. Not synced: owners, access lists,
// extended attributes, and changes of the time or permissions alone. A file
// that is replaced keeps its permissions, but not its owner, access list and
// attributes: it is a new file. Symbolic links, devices, named pipes and
// Windows junctions are left alone on both sides and reported in
// Result.Skipped, as are names that a side cannot hold or, on Windows, cannot
// open, such as "a:b" and "aux". Two names that differ only in case, or in how
// an accent is written, cannot both exist on some systems; the second one is
// then reported too. Hard links become separate files. If several of them are
// deleted on the side where they are separate, a sync may delete only one of
// the links on the other side and report the rest with ErrChanged, for the
// next ones.
//
// Names that start with ".filesync-" belong to this package. On drives that
// cannot store extended attributes, such as USB sticks with FAT or exFAT,
// macOS keeps them in a file "._x" beside each x. On a Mac those are left
// out. A "._x" with no x beside it is reported in Result.Skipped, and so is
// one on the other side. Do not use such names for files of your own there:
// macOS replaces or removes "._x" whenever a program, or a sync, puts an x
// beside it. Other systems take what a Mac left there for ordinary files;
// Options.Ignore can leave them out.
//
// # Limits
//
// A file is read when its size, its times or, where they are reliable, its
// file number (inode) differ from the last sync. So a change that keeps all
// of them is missed, unless Options.Checksum is set. That takes intent on
// Linux and macOS with their own file systems. On Windows, the BSDs, and FAT
// and exFAT drives, only size and modification time can be relied on, and
// there it can happen when a file is replaced with another of the same size
// and time, as programs that unpack archives may do.
//
// Two files that were saved at almost the same moment have the same time
// there: within 2 seconds on FAT, and 10 milliseconds on exFAT. When one is
// moved over the other, the sync notices that the moved one has left its
// place, and reads the files of that size and time again. It does that also
// when a file was deleted or edited, and if one of the others cannot be read
// then, the deletion waits (ErrKept). But nothing shows a move when two such
// files change places, when another one of that size and time takes the old
// place, or when no sync has noted the moved file at the old place, because it
// was saved just before, the sync was stopped, or the file was left out for its
// name (ErrNameClash). Then the folders differ from then on and no sync says
// so, until one runs with Options.Checksum.
//
// A file or folder that was moved is copied again on the other side, and the
// old copy is kept as an old version. So moving much needs as much free space
// there. Files are read once more by the sync after the one that copied them.
// A sync needs about 2 KB of memory per file, and has up to 128 files open.
//
// A sync that is stopped in the middle of a move can leave a side with the
// file in both places. If one of the two is then deleted there, the other one
// stays and is copied back in the sync after the next. If the new one was
// edited since, that is the file, and the old copy goes, unless it is the edited
// one that is deleted. Files that are really there twice, as after both users
// moved one, can both go if each user deletes another one. And where a sync that
// was stopped had moved several files of equal content, it can take one for the
// other: then a deletion may take one more of them along.
//
// A program that keeps writing to a file keeps it from being synced, until a
// sync finds it at rest. On Windows and on file systems that cannot exchange
// two files, a file that is replaced is missing for a moment. On the few
// file systems that can neither rename without replacing nor make hard links
// (FAT on some systems), a file that somebody else makes in the very moment
// between the last check and the rename is lost.
//
// The checks are against accidents, not attacks: do not sync a folder in
// which somebody you do not trust can make changes while the sync runs.
//
// # Status
//
// Experimental: no app uses it yet, and the default limits, Folder and what
// DeleteError reports are not settled; they may change when folders on servers
// are added.
//
// Checked with a simulated user against a plain model, with errors, full disks
// and power cuts at any step, and with a sync in another process that is killed
// again and again while users work in both folders (TestKillModel), on Linux
// with ext4, XFS, Btrfs, tmpfs, NTFS (ntfs-3g, ignoring case), exFAT
// (exfat-fuse) and ciopfs, and on small disks that get full. On macOS and
// Windows the tests with real folders were run before the last changes, which
// are for FUSE drives, but not yet TestKillModel. Not tried: folders on file
// servers (SMB, NFS), a real power cut, and another sync program at work in the
// same folders.
package filesync
