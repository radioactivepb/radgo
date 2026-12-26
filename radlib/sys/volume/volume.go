// Package volume lists the mounted file systems (volumes), reports how
// much space a path has left, mounts, unmounts and ejects removable
// drives, and tells a program when volumes come and go: for a file
// manager's sidebar, a downloader that checks for room before it starts,
// backup and media-import tools, and installers.
//
//	sp, err := volume.SpaceOf(downloadDir)
//	if err == nil && sp.Available < size {
//		return errors.New("not enough space")
//	}
//
//	vols, err := volume.List()
//	for _, v := range vols {
//		if !v.System {
//			addToSidebar(v.Label, v.MountPoint, v.Removable)
//		}
//	}
//
//	events, err := volume.Watch(ctx, 0)
//	for ev := range events {
//		switch ev.Kind {
//		case volume.Added:   addToSidebar(...)
//		case volume.Removed: removeFromSidebar(ev.Volume.MountPoint)
//		}
//	}
//
//	err = volume.Eject(ctx, v.Device, nil) // "safely remove" a USB stick
//
// On Linux the list comes from /proc/self/mountinfo, labels from
// /dev/disk/by-label, the removable flag from /sys/dev/block, and change
// notifications from the kernel (polling /proc/self/mountinfo for
// priority events, as systemd and GIO do). Mount, Unmount and Eject go
// through UDisks2 on the system bus, as file managers do, so the system's
// polkit rules decide what the user may do and may ask for a password.
// On macOS the list comes from getfsstat and change notifications from
// polling. On Windows the list is the drive letters (GetLogicalDrives,
// GetDriveType, GetVolumeInformation) and changes are found by polling.
// Free space comes from statfs or GetDiskFreeSpaceEx.
//
// What is not supported yet: Mount, Unmount and Eject return ErrUnsupported
// on macOS and Windows; the Windows list has drive letters only, not
// volumes mounted on folders, and a USB hard disk there is reported as
// not Removable (Windows calls it a fixed drive); on macOS a volume's
// Label is the last element of its mount point under /Volumes and empty
// otherwise. In a Flatpak or Snap sandbox the list is the sandbox's own
// view of the mounts, and UDisks2 is usually out of reach.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"). On Linux (kernel 6.18, a virtual machine) the
// list, free space and Containing were compared with findmnt and df, Watch
// was run over mounts and unmounts, and Mount, Unmount and Eject against
// UDisks2 2.10.1 and polkit 124 on loop devices and a fake; no physical
// drive was used, so Eject is Experimental. On a Windows 11 x64 PC the list
// and free space agreed with the system's own tools; Watch on Windows has
// never been seen to report a change, so Watch is Experimental. On a Mac (Apple silicon, macOS 27)
// the list, free space, Containing and Watch over a disk image agreed with
// mount, df and diskutil. Other systems return ErrUnsupported.
package volume

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/errs"
)

// Volume is one mounted file system.
type Volume struct {
	// MountPoint is where the file system is mounted: "/", "/home",
	// "/run/media/ann/USB STICK", `C:\`.
	MountPoint string
	// Device is what is mounted: a block device ("/dev/sdb1",
	// "/dev/mapper/luks-…"), a network share ("server:/export",
	// "//server/share", `\\server\share`), a Windows volume name
	// (`\\?\Volume{…}\`), or the file system's own name for kernel file
	// systems ("proc", "tmpfs"). It is what Mount, Unmount and Eject take.
	Device string
	// Type is the file system type as the system names it: "ext4",
	// "btrfs", "vfat", "nfs4", "apfs", "NTFS". Empty when unknown.
	Type string
	// Label is the name the user gave the file system, or empty.
	Label string
	// ReadOnly is true when the file system is mounted read-only.
	ReadOnly bool
	// Removable is true for media and drives the user can take away:
	// USB drives, memory cards in a removable reader, optical discs, and
	// what is built on them (an unlocked encrypted partition).
	Removable bool
	// Network is true for file systems on another machine (NFS, SMB,
	// SSHFS and the like).
	Network bool
	// System is true for the system's plumbing rather than the user's
	// storage: kernel and memory file systems (proc, sysfs, cgroup,
	// tmpfs and the like), mounts under /proc, /sys, /dev, /run (but not
	// /run/media) and /snap on Linux, and volumes macOS marks as not for
	// browsing. A file manager's sidebar leaves them out. "/" is never
	// System.
	System bool
}

// Space is the size of a file system and the room left on it, in bytes.
type Space struct {
	// Total is the file system's size.
	Total uint64
	// Free is the space not in use, including any reserved for the
	// administrator.
	Free uint64
	// Available is the space the calling user can still write to: what a
	// program should compare a download's size against.
	Available uint64
}

// EventKind says what happened to a volume.
type EventKind int

// Kinds of Event.
const (
	// Added: a file system was mounted.
	Added EventKind = iota
	// Removed: a file system was unmounted. Event.Volume is the volume
	// as it was.
	Removed
	// Changed: a mounted volume changed (remounted read-only, a
	// different device on the same mount point).
	Changed
)

// String returns the kind as a lower-case word.
func (k EventKind) String() string {
	switch k {
	case Added:
		return "added"
	case Removed:
		return "removed"
	case Changed:
		return "changed"
	}
	return "unknown"
}

// Event is a change in the list of volumes.
type Event struct {
	Kind   EventKind
	Volume Volume
}

// Errors returned by the package. Errors from Mount, Unmount and Eject
// wrap one of these together with the service's own error.
var (
	// ErrUnsupported: the system offers no way to do this (another
	// operating system, or no UDisks2 service).
	ErrUnsupported = errs.Unsupported("volume: not supported on this system")
	// ErrNotFound: no volume or device by that name.
	ErrNotFound = errors.New("volume: not found")
	// ErrBusy: the file system is in use and cannot be unmounted.
	ErrBusy = errors.New("volume: device is busy")
	// ErrNotAuthorized: the system did not allow it, or the user
	// cancelled the password prompt.
	ErrNotAuthorized = errors.New("volume: not authorized")
	// ErrTooLarge: the system's mount table is larger than
	// DefaultMaxMounts entries or DefaultMaxTableSize bytes.
	ErrTooLarge = errors.New("volume: mount table too large")
)

// Limits on the mount table List reads.
const (
	// DefaultMaxMounts is the most mounts List reads.
	DefaultMaxMounts = 65536
	// DefaultMaxTableSize is the largest mount table List reads, in
	// bytes (Linux's /proc/self/mountinfo).
	DefaultMaxTableSize = 32 << 20
)

// Options are settings for Mount, Unmount and Eject. A nil *Options
// means all defaults.
type Options struct {
	// NoAuthPrompt makes the call fail with ErrNotAuthorized where it
	// would otherwise let the system ask the user for a password. False
	// lets it ask.
	NoAuthPrompt bool
	// Force unmounts file systems even while files on them are open
	// (Unmount and Eject; Linux does a lazy unmount). False refuses with
	// ErrBusy.
	Force bool
}

// List returns the mounted file systems in the order the system lists
// them. A mount hidden under a later mount on the same mount point is
// left out. It returns ErrTooLarge for a mount table over the limits
// and ErrUnsupported on systems the package does not support.
func List() ([]Volume, error) { return list() }

// SpaceOf returns the size of the file system that holds path and the
// space left on it. path may be any file or folder on it. Like os.Stat,
// it can block while a network file system does not answer.
func SpaceOf(path string) (Space, error) { return spaceOf(path) }

// Containing returns the mounted volume that holds path: the one with
// the longest mount point that path, made absolute with its symbolic
// links resolved, lies under. It returns an error wrapping ErrNotFound
// when none does, and an *os.PathError when path does not exist.
//
// On macOS it is the volume the system says path is on, which its name
// does not always show: the home folder, temporary folders and
// applications are on the Data volume, mounted at /System/Volumes/Data
// and marked System, while their paths start at "/".
func Containing(path string) (Volume, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return Volume{}, err
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return Volume{}, err
	}
	vols, err := List()
	if err != nil {
		return Volume{}, err
	}
	if v, ok := holding(vols, real); ok {
		return v, nil
	}
	return Volume{}, &os.PathError{Op: "volume", Path: path, Err: ErrNotFound}
}

// containing finds the volume with the longest mount point holding p.
// fold is true for Windows paths: names compare without case and '\\'
// separates them too.
func containing(vols []Volume, p string, fold bool) (Volume, bool) {
	best, found := -1, false
	var v Volume
	for _, c := range vols {
		mp := c.MountPoint
		if mp == "" || len(mp) <= best {
			continue
		}
		if under(p, mp, fold) {
			best, v, found = len(mp), c, true
		}
	}
	return v, found
}

// mountedAt returns the volume mounted at mp: the last one, which hides
// any before it.
func mountedAt(vols []Volume, mp string) (Volume, bool) {
	for _, v := range slices.Backward(vols) {
		if v.MountPoint == mp {
			return v, true
		}
	}
	return Volume{}, false
}

// unhidden returns vols, which are in mount order, without those hidden
// by a later mount on the same mount point.
func unhidden(vols []Volume) []Volume {
	last := make(map[string]int, len(vols))
	for i, v := range vols {
		last[v.MountPoint] = i
	}
	out := make([]Volume, 0, len(last))
	for i, v := range vols {
		if last[v.MountPoint] == i {
			out = append(out, v)
		}
	}
	return out
}

// folderOf returns the folder that holds the file path, or reports false
// for a folder and for a path that does not exist. A symbolic link's
// folder is that of the file it leads to.
func folderOf(path string) (string, bool) {
	if fi, err := os.Stat(path); err != nil || fi.IsDir() {
		return "", false
	}
	if fi, err := os.Lstat(path); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		if path, err = filepath.EvalSymlinks(path); err != nil {
			return "", false
		}
	}
	return filepath.Dir(path), true
}

// under reports whether p is mp or lies inside it; fold is as for
// containing.
func under(p, mp string, fold bool) bool {
	if len(p) < len(mp) {
		return false
	}
	if fold {
		if !strings.EqualFold(p[:len(mp)], mp) {
			return false
		}
	} else if p[:len(mp)] != mp {
		return false
	}
	isSep := func(c byte) bool { return c == '/' || fold && c == '\\' }
	if len(p) == len(mp) || isSep(mp[len(mp)-1]) {
		return true
	}
	return isSep(p[len(mp)])
}

// Mount mounts the file system on device (a block device such as
// "/dev/sdb1", as Volume.Device or the system's device list names it,
// or a link to one) the way the desktop mounts removable media, and returns its mount
// point (under /run/media/<user> or /media/<user>). A file system that is
// already mounted is not mounted again: its mount point is returned.
// opt may be nil. Mount returns ErrNotFound, ErrNotAuthorized, or
// ErrUnsupported on systems other than Linux or without UDisks2.
func Mount(ctx context.Context, device string, opt *Options) (mountPoint string, err error) {
	return mount(ctx, device, options(opt))
}

// Unmount unmounts the file system on device, everywhere it is mounted.
// With opt.Force it does so even while files on it are open; otherwise a
// file system in use gives ErrBusy. opt may be nil. Unmount returns ErrNotFound (also for a
// device that is not mounted), ErrBusy, ErrNotAuthorized, or
// ErrUnsupported on systems other than Linux or without UDisks2.
func Unmount(ctx context.Context, device string, opt *Options) error {
	return unmount(ctx, device, options(opt))
}

// Eject makes the drive that holds device safe to remove, as a file
// manager's "Eject" or "Safely remove" does: it unmounts every file
// system on the drive (any of its partitions, and file systems inside
// encrypted partitions, which it then locks) everywhere it is mounted, ejects the medium if the
// drive can eject (an optical disc, some card readers), and powers the
// drive off if the system allows it (USB drives). Once Eject returns nil
// the drive may be unplugged, even when it could not be powered off.
// device may be the whole drive or any partition on it. opt may be nil.
// Eject returns ErrNotFound, ErrBusy, ErrNotAuthorized, or
// ErrUnsupported for a device on no drive (a loop device), on systems
// other than Linux, or without UDisks2.
//
// ErrBusy also means that something else still uses the drive: swap on
// it, or a device built on it (LVM, software RAID), which Eject does not
// take down, with or without opt.Force; or the system says the drive is
// busy when asked to power it off. With opt.Force files still open are
// cut off, and what their programs had not written yet can be lost.
//
// Experimental: no physical drive has been ejected or powered off;
// encrypted drives only met a fake.
func Eject(ctx context.Context, device string, opt *Options) error {
	return eject(ctx, device, options(opt))
}

func options(o *Options) Options {
	if o == nil {
		return Options{}
	}
	return *o
}

// DefaultWatchInterval is how often Watch reads the mount list on
// systems that do not announce changes.
const DefaultWatchInterval = 2 * time.Second

// Watch reports volumes that are mounted, unmounted or changed until
// ctx ends, which closes the channel. On Linux the kernel announces
// changes; elsewhere the list is read every interval (0 means
// DefaultWatchInterval, and it is at least 100 ms). Events for one
// change come in mount point order. Watch returns the error List would
// for the first reading; later errors from reading the list are
// skipped, and the next reading compares against the last good one. The
// channel is buffered; while the receiver is slow, Watch waits for it
// and reports the changes it then finds, so no change is lost but
// several may be merged. On Linux each Watch keeps one OS thread blocked
// waiting for the kernel's notice until ctx ends, so programs should
// share one Watch rather than start many.
//
// Experimental: never seen to report a change on a real Windows machine.
func Watch(ctx context.Context, interval time.Duration) (<-chan Event, error) {
	if interval <= 0 {
		interval = DefaultWatchInterval
	}
	interval = max(interval, 100*time.Millisecond)
	// Watch for changes before the first reading, so a change between
	// the two is not missed.
	trig, stop := changes(ctx, interval)
	last, err := List()
	if err != nil {
		stop()
		return nil, err
	}
	ch := make(chan Event, 16)
	go func() {
		defer close(ch)
		defer stop()
		watchLoop(ctx, last, trig, List, ch)
	}()
	return ch, nil
}

// watchLoop reads the list each time trig fires and sends the
// differences from the last list.
func watchLoop(ctx context.Context, last []Volume, trig <-chan struct{}, read func() ([]Volume, error), ch chan<- Event) {
	for {
		select {
		case <-ctx.Done():
			return
		case _, ok := <-trig:
			if !ok {
				return
			}
		}
		cur, err := read()
		if err != nil {
			continue
		}
		for _, e := range diff(last, cur) {
			select {
			case ch <- e:
			case <-ctx.Done():
				return
			}
		}
		last = cur
	}
}

// diff returns the events that turn old into cur, keyed by mount point
// and sorted by it, removals first.
func diff(old, cur []Volume) []Event {
	om := make(map[string]Volume, len(old))
	for _, v := range old {
		om[v.MountPoint] = v
	}
	cm := make(map[string]Volume, len(cur))
	for _, v := range cur {
		cm[v.MountPoint] = v
	}
	var rm, other []Event
	for mp, v := range om {
		if _, ok := cm[mp]; !ok {
			rm = append(rm, Event{Removed, v})
		}
	}
	for mp, v := range cm {
		o, ok := om[mp]
		switch {
		case !ok:
			other = append(other, Event{Added, v})
		case o != v:
			other = append(other, Event{Changed, v})
		}
	}
	sortEvents(rm)
	sortEvents(other)
	return append(rm, other...)
}

func sortEvents(es []Event) {
	slices.SortFunc(es, func(a, b Event) int { return strings.Compare(a.Volume.MountPoint, b.Volume.MountPoint) })
}
