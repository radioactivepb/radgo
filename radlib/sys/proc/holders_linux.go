package proc

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

func findHolders(ctx context.Context, dir string) ([]Holder, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, fmt.Errorf("proc: holders: %w", err)
	}
	dir, err := resolveDir(dir)
	if err != nil {
		return nil, false, err
	}
	d, err := os.Open(procRoot)
	if err != nil {
		return nil, false, fmt.Errorf("proc: holders: %w", err)
	}
	names, err := d.Readdirnames(-1)
	d.Close()
	if err != nil {
		return nil, false, fmt.Errorf("proc: holders: %w", err)
	}
	var pids []int
	for _, n := range names {
		if pid, err := strconv.Atoi(n); err == nil && pid > 0 && pid != os.Getpid() {
			pids = append(pids, pid)
		}
	}
	slices.Sort(pids)

	euid := os.Geteuid()
	users := userNames{}
	complete := true
	var out []Holder
	for _, pid := range pids {
		if err := ctx.Err(); err != nil {
			return nil, false, fmt.Errorf("proc: holders: %w", err)
		}
		base := procRoot + "/" + strconv.Itoa(pid)
		// The owner of /proc/<pid> itself is the effective user, also
		// for a non-dumpable process, whose files inside belong to root.
		fi, err := os.Stat(base)
		if err != nil {
			continue // ended
		}
		if st, ok := fi.Sys().(*syscall.Stat_t); !ok || int(st.Uid) != euid {
			continue
		}
		set := &pathSet{dir: dir}
		if !readHeld(base, set) {
			complete = false
		}
		if len(set.paths) == 0 {
			continue
		}
		p, err := read(pid, users)
		if err != nil {
			continue // ended, so it holds nothing any more
		}
		out = append(out, Holder{Process: p, Paths: set.sorted()})
	}
	return out, complete, nil
}

// readHeld adds to set what the process at base (/proc/<pid>) holds, and
// reports whether all of it could be read. A process that ended meanwhile
// holds nothing and counts as read.
func readHeld(base string, set *pathSet) bool {
	if threadEnded(base) {
		// The main thread has ended (a zombie); other threads may still
		// run, and their files are then found under task/ only.
		if base = liveThread(base); base == "" {
			return true
		}
	}
	failed := false
	note := func(err error) {
		if err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ESRCH) {
			failed = true
		}
	}
	link := func(name string) {
		target, err := os.Readlink(name)
		if err != nil {
			note(err)
			return
		}
		addKernelPath(set, target, func(at fs.FileInfo) bool {
			held, err := os.Stat(name) // the file itself, not the path
			return err == nil && os.SameFile(held, at)
		})
	}

	link(base + "/cwd")

	if d, err := os.Open(base + "/fd"); err != nil {
		note(err)
	} else {
		fds, err := d.Readdirnames(-1)
		d.Close()
		note(err)
		for _, fd := range fds {
			link(base + "/fd/" + fd)
		}
	}

	note(readMaps(base+"/maps", set))

	// A process that is exiting refuses to be read just before it goes;
	// it has no memory left, which its status file shows.
	return !failed || !hasMemory(base)
}

// threadEnded reports whether the process or thread at base is a zombie.
func threadEnded(base string) bool {
	b, err := readCapped(base+"/stat", 4096)
	if err != nil {
		return false
	}
	st, err := parseStat(b)
	return err == nil && (st.state == 'Z' || st.state == 'X')
}

// liveThread returns the directory of a thread under base that has not
// ended, or "".
func liveThread(base string) string {
	d, err := os.Open(base + "/task")
	if err != nil {
		return ""
	}
	defer d.Close()
	tids, err := d.Readdirnames(-1)
	if err != nil {
		return ""
	}
	for _, tid := range tids {
		t := base + "/task/" + tid
		if hasMemory(t) {
			return t
		}
	}
	return ""
}

// hasMemory reports whether the process or thread at base still runs
// with memory of its own: not gone, a zombie, exiting or a kernel thread.
// When its status cannot be told, it reports true.
func hasMemory(base string) bool {
	b, err := readCapped(base+"/status", 64<<10)
	if err != nil {
		return !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ESRCH)
	}
	return strings.Contains(string(b), "\nVmSize:")
}

// readMaps adds the files mapped into a process's memory.
func readMaps(name string, set *pathSet) error {
	f, err := os.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	r := bufio.NewReader(f)
	last := ""
	for {
		line, err := r.ReadString('\n')
		if ino, path, ok := parseMapsLine(strings.TrimSuffix(line, "\n")); ok && path != last {
			last = path // one file is usually mapped in several pieces
			addKernelPath(set, path, func(at fs.FileInfo) bool {
				st, ok := at.Sys().(*syscall.Stat_t)
				return ok && uint64(st.Ino) == ino
			})
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// parseMapsLine reads one line of /proc/<pid>/maps:
//
//	address perms offset device inode    pathname
//
// ok is false for a mapping of no file. The kernel writes a newline in a
// name as \012 and leaves every other byte alone.
func parseMapsLine(line string) (ino uint64, path string, ok bool) {
	rest := line
	for i := range 5 {
		field, after, found := strings.Cut(rest, " ")
		if !found {
			return 0, "", false
		}
		if i == 4 {
			n, err := strconv.ParseUint(field, 10, 64)
			if err != nil {
				return 0, "", false
			}
			ino = n
		}
		rest = after
	}
	path = strings.TrimLeft(rest, " ")
	if !strings.HasPrefix(path, "/") {
		return 0, "", false // anonymous, [heap], [stack] and the like
	}
	return ino, strings.ReplaceAll(path, `\012`, "\n"), true
}

// addKernelPath adds a path as /proc reports it. The kernel appends
// " (deleted)" to the path of a removed file; it is stripped, unless the
// file really is named so, which isHeld tells from what is at that path.
func addKernelPath(set *pathSet, path string, isHeld func(at fs.FileInfo) bool) {
	if !strings.HasPrefix(path, set.dir) {
		return // most are elsewhere: spare the lookups
	}
	if plain, ok := strings.CutSuffix(path, " (deleted)"); ok {
		if at, err := os.Lstat(path); err != nil || !isHeld(at) {
			path = plain
		}
	}
	set.add(path)
}
