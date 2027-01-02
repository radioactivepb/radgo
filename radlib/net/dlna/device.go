package dlna

import (
	"context"
	"fmt"
	"net/url"
	"strings"
)

const (
	maxDescription = 512 << 10
	maxDevices     = 32 // in one description
	maxIcons       = 16

	deviceServer   = "urn:schemas-upnp-org:device:MediaServer:"
	deviceRenderer = "urn:schemas-upnp-org:device:MediaRenderer:"

	serviceContent   = "urn:schemas-upnp-org:service:ContentDirectory:"
	serviceTransport = "urn:schemas-upnp-org:service:AVTransport:"
	serviceRendering = "urn:schemas-upnp-org:service:RenderingControl:"
	serviceManager   = "urn:schemas-upnp-org:service:ConnectionManager:"
)

// service is where one kind of command goes.
type service struct {
	kind    string // its type, which names the commands' namespace
	control string
	scpd    string // the description of its commands
}

type description struct {
	server   *Server
	renderer *Renderer
}

// describe reads the description at location and makes of it what it holds.
func describe(ctx context.Context, location string, o *Options) (description, error) {
	var out description
	loc, err := url.Parse(location)
	if err != nil || loc.Scheme != "http" && loc.Scheme != "https" || loc.Host == "" || loc.User != nil {
		return out, fmt.Errorf("%w: %q", ErrForeign, location)
	}
	d := newDevice(ctx, loc, o)
	d.Location = location
	g := d.guard
	data, err := get(ctx, d.own, location, maxDescription)
	if err != nil {
		return out, err
	}
	root, err := parseXML(data)
	if err != nil {
		return out, err
	}
	base := loc
	if b := g.address(loc, root.value("URLBase"), true); b != "" {
		base, _ = url.Parse(b)
	}

	// A device may hold others: a router that is also a media server.
	queue := []*node{root.child("device")}
	for i := 0; i < len(queue) && i < maxDevices; i++ {
		n := queue[i]
		if n == nil {
			continue
		}
		if list := n.child("deviceList"); list != nil {
			queue = append(queue, list.kids...)
		}
		kind := n.value("deviceType")
		isServer := strings.HasPrefix(kind, deviceServer) && out.server == nil
		isRenderer := strings.HasPrefix(kind, deviceRenderer) && out.renderer == nil
		if !isServer && !isRenderer {
			continue
		}
		dev := d
		dev.ID = clean(n.value("UDN"))
		dev.Name = clean(n.value("friendlyName"))
		dev.Manufacturer = clean(n.value("manufacturer"))
		dev.Model = clean(strings.TrimSpace(n.value("modelName") + " " + n.value("modelNumber")))
		if icons := n.child("iconList"); icons != nil {
			for _, k := range icons.kids {
				u := g.address(base, k.value("url"), false)
				if u == "" || len(dev.Icons) == maxIcons {
					continue
				}
				dev.Icons = append(dev.Icons, Icon{URL: u, MIME: clean(k.value("mimetype")),
					Width: int(min(number(k.value("width")), 1<<20)), Height: int(min(number(k.value("height")), 1<<20))})
			}
		}
		services := map[string]service{}
		if list := n.child("serviceList"); list != nil {
			for _, s := range list.kids {
				t := s.value("serviceType")
				for _, want := range []string{serviceContent, serviceTransport, serviceRendering, serviceManager} {
					// The type goes into headers and requests as it is.
					version, ok := strings.CutPrefix(t, want)
					if !ok || version == "" || len(version) > 3 || strings.Trim(version, "0123456789") != "" {
						continue
					}
					control := g.address(base, s.value("controlURL"), true)
					if _, have := services[want]; !have && control != "" {
						services[want] = service{t, control, g.address(base, s.value("SCPDURL"), true)}
					}
				}
			}
		}
		if c, ok := services[serviceContent]; ok && isServer {
			out.server = &Server{Device: dev, content: c}
		}
		if t, ok := services[serviceTransport]; ok && isRenderer {
			out.renderer = &Renderer{Device: dev, transport: t,
				rendering: services[serviceRendering], manager: services[serviceManager]}
		}
	}
	return out, nil
}

// OpenServer reads the description at location, as Find would. It is for a
// server whose address is known; location is what Device.Location held.
func OpenServer(ctx context.Context, location string, o *Options) (*Server, error) {
	if o == nil {
		o = &Options{}
	}
	d, err := describe(ctx, location, o)
	if err != nil {
		return nil, err
	}
	if d.server == nil {
		return nil, fmt.Errorf("%w: no media server at %q", ErrNotDevice, location)
	}
	return d.server, nil
}

// OpenRenderer is OpenServer for a renderer.
func OpenRenderer(ctx context.Context, location string, o *Options) (*Renderer, error) {
	if o == nil {
		o = &Options{}
	}
	d, err := describe(ctx, location, o)
	if err != nil {
		return nil, err
	}
	if d.renderer == nil {
		return nil, fmt.Errorf("%w: no renderer at %q", ErrNotDevice, location)
	}
	return d.renderer, nil
}
