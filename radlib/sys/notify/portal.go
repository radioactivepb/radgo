//go:build unix && !darwin

package notify

import (
	"bytes"
	"context"
	"image/png"
	"strings"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

const (
	portalName  = "org.freedesktop.portal.Desktop"
	portalPath  = "/org/freedesktop/portal/desktop"
	portalIface = "org.freedesktop.portal.Notification"
)

type portalBackend struct {
	bus  *dbus.Client
	stop func()
}

func openPortal(ctx context.Context, o Options, emit func(Event)) (backend, Backend, error) {
	bus, err := dbus.SessionClientContext(ctx)
	if err != nil {
		return nil, "", ErrUnavailable
	}
	cctx, cancel := bound(ctx, o.CallTimeout)
	_, err = bus.GetProperty(cctx, portalName, portalPath, portalIface, "version")
	cancel()
	if err != nil {
		bus.Close()
		return nil, "", ErrUnavailable
	}
	sctx, cancel := bound(ctx, o.CallTimeout)
	defer cancel()
	stop, err := bus.Subscribe(sctx, dbus.Match{Sender: portalName, Path: portalPath, Iface: portalIface, Member: "ActionInvoked"}, func(m *dbus.Message) {
		vs, err := m.Values()
		if err != nil || len(vs) < 2 {
			return
		}
		id, _ := vs[0].(string)
		action, _ := vs[1].(string)
		ev := Event{ID: id, Action: action}
		// Version 2 passes platform data (the activation token) as the
		// last element of the parameter array.
		if len(vs) == 3 {
			if params, ok := vs[2].([]any); ok {
				for _, p := range params {
					if pd, ok := p.(map[string]any); ok {
						if tok, ok := pd["activation-token"].(string); ok {
							ev.ActivationToken = tok
						}
					}
				}
			}
		}
		emit(ev)
	})
	if err != nil {
		bus.Close()
		return nil, "", err
	}
	return &portalBackend{bus: bus, stop: stop}, Portal, nil
}

func (p *portalBackend) send(ctx context.Context, id string, n *Notification) error {
	v := map[string]any{"title": n.Title}
	if n.Body != "" {
		v["body"] = n.Body
	}
	switch {
	case n.Image != nil:
		var buf bytes.Buffer
		if err := png.Encode(&buf, n.Image); err != nil {
			return err
		}
		v["icon"] = dbus.Variant{Sig: "(sv)", Value: []any{"bytes", dbus.Variant{Sig: "ay", Value: buf.Bytes()}}}
	case n.Icon != "" && !strings.HasPrefix(n.Icon, "/"):
		v["icon"] = dbus.Variant{Sig: "(sv)", Value: []any{"themed", dbus.Variant{Sig: "as", Value: []string{n.Icon}}}}
	}
	switch n.Urgency {
	case Low:
		v["priority"] = "low"
	case Critical:
		v["priority"] = "urgent"
	default:
		v["priority"] = "normal"
	}
	var buttons []any
	for _, a := range n.Actions {
		if a.ID == DefaultAction {
			v["default-action"] = DefaultAction
			continue
		}
		buttons = append(buttons, map[string]any{"label": a.Label, "action": a.ID})
	}
	if _, ok := v["default-action"]; !ok {
		v["default-action"] = DefaultAction
	}
	if len(buttons) > 0 {
		v["buttons"] = dbus.Variant{Sig: "aa{sv}", Value: buttons}
	}
	if n.Category != "" {
		v["category"] = n.Category
	}
	_, err := p.bus.Call(ctx, portalName, portalPath, portalIface, "AddNotification", "sa{sv}", id, v)
	return err
}

func (p *portalBackend) withdraw(ctx context.Context, id string) error {
	_, err := p.bus.Call(ctx, portalName, portalPath, portalIface, "RemoveNotification", "s", id)
	return err
}

func (p *portalBackend) capabilities(context.Context) ([]string, error) {
	return []string{"actions", "body", "icon-static", "persistence"}, nil
}

func (p *portalBackend) close() error {
	p.stop()
	return p.bus.Close()
}
