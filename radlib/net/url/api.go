package url

import (
	"strconv"
	"strings"
)

// String returns the serialized URL (the href).
func (u *URL) String() string { return u.serialize(false) }

func (u *URL) serialize(excludeFragment bool) string {
	var b strings.Builder
	b.WriteString(u.Scheme)
	b.WriteByte(':')
	if u.Host != nil {
		b.WriteString("//")
		if u.includesCredentials() {
			b.WriteString(u.Username)
			if u.Password != "" {
				b.WriteByte(':')
				b.WriteString(u.Password)
			}
			b.WriteByte('@')
		}
		b.WriteString(u.Host.String())
		if u.Port != -1 {
			b.WriteByte(':')
			b.WriteString(strconv.Itoa(u.Port))
		}
	} else if !u.Opaque && len(u.Path) > 1 && u.Path[0] == "" {
		b.WriteString("/.")
	}
	b.WriteString(u.Pathname())
	if u.Query != nil {
		b.WriteByte('?')
		b.WriteString(*u.Query)
	}
	if !excludeFragment && u.Fragment != nil {
		b.WriteByte('#')
		b.WriteString(*u.Fragment)
	}
	return b.String()
}

// StringNoFragment serializes u without its fragment.
func (u *URL) StringNoFragment() string { return u.serialize(true) }

// Href returns the serialized URL.
func (u *URL) Href() string { return u.String() }

// Protocol returns the scheme followed by ':'.
func (u *URL) Protocol() string { return u.Scheme + ":" }

// HostPort returns the serialized host and, if set, ':' and the port (the
// "host" getter of the URL interface).
func (u *URL) HostPort() string {
	if u.Host == nil {
		return ""
	}
	if u.Port == -1 {
		return u.Host.String()
	}
	return u.Host.String() + ":" + strconv.Itoa(u.Port)
}

// Hostname returns the serialized host.
func (u *URL) Hostname() string {
	if u.Host == nil {
		return ""
	}
	return u.Host.String()
}

// PortString returns the port, or "" when it is null.
func (u *URL) PortString() string {
	if u.Port == -1 {
		return ""
	}
	return strconv.Itoa(u.Port)
}

// Pathname returns the serialized path.
func (u *URL) Pathname() string {
	if u.Opaque {
		return u.Path[0]
	}
	var b strings.Builder
	for _, s := range u.Path {
		b.WriteByte('/')
		b.WriteString(s)
	}
	return b.String()
}

// Search returns "?" and the query, or "" when the query is null or empty.
func (u *URL) Search() string {
	if u.Query == nil || *u.Query == "" {
		return ""
	}
	return "?" + *u.Query
}

// Hash returns "#" and the fragment, or "" when it is null or empty.
func (u *URL) Hash() string {
	if u.Fragment == nil || *u.Fragment == "" {
		return ""
	}
	return "#" + *u.Fragment
}

// Origin returns the serialized origin: "scheme://host[:port]" for tuple
// origins, or "null" for opaque ones.
func (u *URL) Origin() string {
	switch u.Scheme {
	case "blob":
		if u.Opaque || len(u.Path) > 0 {
			inner, err := Parse(u.Pathname())
			if err == nil && (inner.Scheme == "http" || inner.Scheme == "https") {
				return inner.Origin()
			}
		}
		return "null"
	case "ftp", "http", "https", "ws", "wss":
		return u.Scheme + "://" + u.HostPort()
	}
	return "null"
}

// SetHref replaces u with the result of parsing href.
func (u *URL) SetHref(href string) error {
	n, err := Parse(href)
	if err != nil {
		return err
	}
	enc := u.QueryEncoder
	*u = *n
	u.QueryEncoder = enc
	return nil
}

// SetProtocol implements the protocol setter.
func (u *URL) SetProtocol(v string) { parse(v+":", nil, u, stateSchemeStart) }

// SetUsername implements the username setter.
func (u *URL) SetUsername(v string) {
	if u.cannotHaveUserPassPort() {
		return
	}
	u.Username = PercentEncode(v, UserinfoSet)
}

// SetPassword implements the password setter.
func (u *URL) SetPassword(v string) {
	if u.cannotHaveUserPassPort() {
		return
	}
	u.Password = PercentEncode(v, UserinfoSet)
}

// SetHostPort implements the host setter.
func (u *URL) SetHostPort(v string) {
	if u.Opaque {
		return
	}
	// The standard modifies the URL in place, so a failure part way
	// through (such as an invalid port) keeps what was already set.
	parse(v, nil, u, stateHost)
}

// SetHostname implements the hostname setter.
func (u *URL) SetHostname(v string) {
	if u.Opaque {
		return
	}
	// The standard modifies the URL in place, so a failure part way
	// through (such as an invalid port) keeps what was already set.
	parse(v, nil, u, stateHostname)
}

// SetPort implements the port setter.
func (u *URL) SetPort(v string) {
	if u.cannotHaveUserPassPort() {
		return
	}
	if v == "" {
		u.Port = -1
		return
	}
	// The standard modifies the URL in place, so a failure part way
	// through (such as an invalid port) keeps what was already set.
	parse(v, nil, u, statePort)
}

// SetPathname implements the pathname setter.
func (u *URL) SetPathname(v string) {
	if u.Opaque {
		return
	}
	u.Path = nil
	parse(v, nil, u, statePathStart)
}

// SetSearch implements the search setter.
func (u *URL) SetSearch(v string) {
	if v == "" {
		u.Query = nil
		return
	}
	v = strings.TrimPrefix(v, "?")
	u.Query = strp("")
	parse(v, nil, u, stateQuery)
}

// SetHash implements the hash setter.
func (u *URL) SetHash(v string) {
	if v == "" {
		u.Fragment = nil
		return
	}
	v = strings.TrimPrefix(v, "#")
	u.Fragment = strp("")
	parse(v, nil, u, stateFragment)
}
