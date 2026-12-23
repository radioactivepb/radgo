package fswatch

func init() {
	watchedHooks = append(watchedHooks, func(be backend, p string) (bool, bool) {
		in, ok := be.(*inotify)
		if !ok {
			return false, false
		}
		in.mu.Lock()
		defer in.mu.Unlock()
		_, watched := in.path[p]
		return watched, true
	})
}
