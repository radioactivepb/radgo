package service

import (
	"log/slog"
	"os"
)

// DefaultMaxLogEntry bounds one journald or Event Log entry: 1 MiB. Beyond
// it long attribute values and the message are cut and end in
// "[truncated]"; a journald entry whose attributes still do not fit loses
// the last ones and gets the field TRUNCATED=1. Event Log strings are
// further cut to 31,839 characters, the ReportEventW limit.
const DefaultMaxLogEntry = 1 << 20

// LogOptions configures NewLogHandler. The zero value is all defaults.
type LogOptions struct {
	// Level is the lowest level written to journald or the Event Log. Nil
	// means slog.LevelInfo. Fallback keeps its own level.
	Level slog.Leveler
	// Fallback handles records when there is no service log to write to.
	// Nil means a slog.TextHandler on stderr at Level.
	Fallback slog.Handler
}

// NewLogHandler returns a slog.Handler for the service named name.
//
// Under systemd (it started the process, or stderr goes to the journal)
// it writes to journald in the native protocol: the message, a priority
// from the level, SYSLOG_IDENTIFIER=name, the source position, and each
// attribute as a field. Field names are the attribute key in upper case
// with groups joined by '_' (the attribute user_id in group myapp becomes
// MYAPP_USER_ID); characters other than letters, digits and '_' become
// '_', names are cut to 64 bytes, never start with '_' or a digit, and
// names the handler sets itself get the prefix ATTR_.
//
// Under the Windows SCM it writes to the Application event log with name
// as the source (Install registers it). Otherwise it returns
// opt.Fallback. The handler is safe for concurrent use; write errors are
// returned from Handle.
func NewLogHandler(name string, opt *LogOptions) slog.Handler {
	var o LogOptions
	if opt != nil {
		o = *opt
	}
	if o.Level == nil {
		o.Level = slog.LevelInfo
	}
	if h := platformLogHandler(name, &o); h != nil {
		return h
	}
	if o.Fallback != nil {
		return o.Fallback
	}
	return slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: o.Level})
}
