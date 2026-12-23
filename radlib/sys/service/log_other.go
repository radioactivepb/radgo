//go:build !linux && !windows

package service

import "log/slog"

func platformLogHandler(name string, o *LogOptions) slog.Handler { return nil }
