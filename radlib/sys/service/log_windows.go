package service

import "log/slog"

// platformLogHandler returns nil until the Event Log handler lands (#14
// slice 3).
func platformLogHandler(name string, o *LogOptions) slog.Handler { return nil }
