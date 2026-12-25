package proc

// Ancestors returns the processes in list that pid descends from,
// following PPID links, nearest first: its parent, then the parent's
// parent, and so on. pid itself is not included, and the result is nil
// when list does not hold pid. list is not changed.
//
// The chain holds only what is in list. A process that has exited is
// missing from it: Windows leaves its children's PPID as it was, so the
// chain stops there, while Linux and macOS give the children a new
// parent, with which it goes on. Either way, not finding a process here
// does not prove that it did not start pid.
//
// As Descendants does, Ancestors drops a link to a parent that started
// after its child, which is a new process under a reused PID; when
// either start time is unknown the link is followed. The chain also
// ends at a PPID of 0 (no parent) and rather than go round a loop.
//
// Experimental: new in 0.7.
func Ancestors(list []Process, pid int) []Process {
	byPID := make(map[int]int, len(list))
	for i, p := range list {
		byPID[p.PID] = i
	}
	i, ok := byPID[pid]
	if !ok {
		return nil
	}
	var out []Process
	seen := map[int]bool{pid: true}
	for child := list[i]; child.PPID > 0 && !seen[child.PPID]; {
		i, ok := byPID[child.PPID]
		if !ok {
			break
		}
		parent := list[i]
		if !parent.Start.IsZero() && !child.Start.IsZero() && child.Start.Before(parent.Start) {
			break
		}
		seen[parent.PID] = true
		out = append(out, parent)
		child = parent
	}
	return out
}
