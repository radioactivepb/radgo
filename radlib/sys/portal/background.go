//go:build unix

package portal

import "context"

// BackgroundOptions configure RequestBackground. A nil
// *BackgroundOptions is the same as a zero one: no reason, and no
// autostart (an earlier one is removed).
type BackgroundOptions struct {
	// Parent identifies the program's window, as FileOptions.Parent does.
	Parent string
	// Reason is shown to the user when the desktop asks.
	Reason string
	// Autostart asks to start the program at login; false removes an
	// earlier autostart.
	Autostart bool
	// CommandLine is the command to start, inside the sandbox. Empty
	// means the sandbox's default command.
	CommandLine []string
	// DBusActivatable starts the program by D-Bus activation instead.
	DBusActivatable bool
}

// RequestBackground asks to keep running in the background, and
// optionally to start at login, through the Background portal (used by
// sandboxed programs; the desktop may ask the user). It returns what
// was granted.
//
// It is meant for sandboxed programs. For others the desktop cannot
// tell which application asks: KDE Plasma 5.27 then writes an autostart
// entry without a name. Use sys/autostart there.
func (p *Portal) RequestBackground(ctx context.Context, o *BackgroundOptions) (background, autostart bool, err error) {
	if o == nil {
		o = &BackgroundOptions{}
	}
	opts := map[string]any{"autostart": o.Autostart}
	if o.Reason != "" {
		opts["reason"] = o.Reason
	}
	if len(o.CommandLine) > 0 {
		opts["commandline"] = o.CommandLine
	}
	if o.DBusActivatable {
		opts["dbus-activatable"] = true
	}
	res, err := p.request(ctx, "org.freedesktop.portal.Background", "RequestBackground", "sa{sv}", opts, o.Parent)
	if err != nil {
		return false, false, err
	}
	background, _ = res["background"].(bool)
	autostart, _ = res["autostart"].(bool)
	return background, autostart, nil
}

// SetBackgroundStatus sets the short status message the desktop shows
// for the program while it runs in the background (Background version 2).
// Only sandboxed programs may set it (others get an *Error), and the
// message is one line of at most 96 characters.
func (p *Portal) SetBackgroundStatus(ctx context.Context, message string) error {
	_, err := p.call(ctx, busName, objPath, "org.freedesktop.portal.Background", "SetStatus", "a{sv}",
		map[string]any{"message": message})
	return err
}
