package davtest

import (
	"bytes"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type lock struct {
	token   string
	path    string
	depth   string // "0" or "infinity"
	owner   []byte
	timeout time.Duration // 0: infinite
}

func (l *lock) discovery(s *Server) string {
	t := "Infinite"
	if l.timeout > 0 {
		t = "Second-" + strconv.Itoa(int(l.timeout/time.Second))
	}
	var b strings.Builder
	b.WriteString("<D:activelock><D:locktype><D:write/></D:locktype><D:lockscope><D:exclusive/></D:lockscope>")
	b.WriteString("<D:depth>" + l.depth + "</D:depth>")
	if len(l.owner) > 0 {
		b.WriteString("<D:owner>")
		b.Write(l.owner)
		b.WriteString("</D:owner>")
	}
	b.WriteString("<D:timeout>" + t + "</D:timeout>")
	b.WriteString("<D:locktoken><D:href>" + xmlEsc(l.token) + "</D:href></D:locktoken>")
	b.WriteString("<D:lockroot><D:href>" + xmlEsc(s.href(l.path)) + "</D:href></D:lockroot></D:activelock>")
	return b.String()
}

// covering returns the lock on p or on an ancestor with depth infinity.
func (s *Server) covering(p string) *lock {
	if l := s.locks[p]; l != nil {
		return l
	}
	for d := parentOf(p); ; d = parentOf(d) {
		if l := s.locks[d]; l != nil && l.depth == "infinity" {
			return l
		}
		if d == "/" {
			return nil
		}
	}
}

// hasToken reports whether the request's If header names l's token.
func hasToken(r *http.Request, l *lock) bool {
	return strings.Contains(r.Header.Get("If"), "<"+l.token+">")
}

// bindOK answers 423 and returns false when adding or removing p as a
// member needs a token the request lacks: a lock on p's parent (any
// depth) protects its membership.
func (s *Server) bindOK(w http.ResponseWriter, r *http.Request, p string) bool {
	if l := s.covering(parentOf(p)); l != nil && !hasToken(r, l) {
		davError(w, http.StatusLocked, dav("lock-token-submitted"))
		return false
	}
	if l := s.locks[parentOf(p)]; l != nil && !hasToken(r, l) {
		davError(w, http.StatusLocked, dav("lock-token-submitted"))
		return false
	}
	return true
}

// subtreeOK answers 423 and returns false when p or anything below it
// is locked by a token the request lacks.
func (s *Server) subtreeOK(w http.ResponseWriter, r *http.Request, p string) bool {
	if !s.lockOK(w, r, p) {
		return false
	}
	for k, l := range s.locks {
		if strings.HasSuffix(p, "/") && strings.HasPrefix(k, p) && !hasToken(r, l) {
			davError(w, http.StatusLocked, dav("lock-token-submitted"))
			return false
		}
	}
	return true
}

// lockOK answers 423 and returns false when p is locked and the request's
// If header does not carry the token.
func (s *Server) lockOK(w http.ResponseWriter, r *http.Request, p string) bool {
	l := s.covering(p)
	if l == nil || hasToken(r, l) {
		return true
	}
	davError(w, http.StatusLocked, dav("lock-token-submitted"))
	return false
}

func parseTimeout(h string) time.Duration {
	for _, f := range strings.Split(h, ",") {
		f = strings.TrimSpace(f)
		if n, ok := strings.CutPrefix(f, "Second-"); ok {
			if v, err := strconv.Atoi(n); err == nil && v > 0 {
				return time.Duration(v) * time.Second
			}
		}
	}
	return 0
}

func (s *Server) lockReply(w http.ResponseWriter, l *lock, code int) {
	w.Header().Set("Content-Type", `application/xml; charset="utf-8"`)
	w.Header().Set("Lock-Token", "<"+l.token+">")
	w.WriteHeader(code)
	w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>` + "\n<D:prop" + rootNS + "><D:lockdiscovery>" + l.discovery(s) + "</D:lockdiscovery></D:prop>"))
}

func (s *Server) lock(w http.ResponseWriter, r *http.Request, p string, body []byte) {
	if len(bytes.TrimSpace(body)) == 0 {
		// Refresh.
		n := s.find(p)
		var l *lock
		if n != nil {
			l = s.covering(s.key(p))
		}
		if l == nil || !strings.Contains(r.Header.Get("If"), "<"+l.token+">") {
			davError(w, http.StatusPreconditionFailed, dav("lock-token-matches-request-uri"))
			return
		}
		if t := parseTimeout(r.Header.Get("Timeout")); t > 0 {
			l.timeout = t
		}
		s.lockReply(w, l, http.StatusOK)
		return
	}
	e, err := parse(body)
	if err != nil || e.XMLName != dav("lockinfo") {
		http.Error(w, "bad lockinfo", 400)
		return
	}
	if sc := e.child("DAV:", "lockscope"); sc == nil || sc.child("DAV:", "exclusive") == nil {
		w.WriteHeader(http.StatusPreconditionFailed) // shared locks not supported here
		return
	}
	depth := "infinity"
	if r.Header.Get("Depth") == "0" {
		depth = "0"
	}
	code := http.StatusOK
	if s.find(p) == nil {
		parent := s.nodes[parentOf(p)]
		if parent == nil || !parent.coll {
			w.WriteHeader(http.StatusConflict)
			return
		}
		if s.covering(p) != nil || !s.bindOK(w, r, p) {
			if s.covering(p) != nil {
				davError(w, http.StatusLocked, dav("no-conflicting-lock"))
			}
			return
		}
		s.store(p, nil, "")
		code = http.StatusCreated
	}
	p = s.key(p)
	if s.covering(p) != nil {
		davError(w, http.StatusLocked, dav("no-conflicting-lock"))
		return
	}
	if depth == "infinity" && strings.HasSuffix(p, "/") {
		for k := range s.locks {
			if strings.HasPrefix(k, p) {
				davError(w, http.StatusLocked, dav("no-conflicting-lock"))
				return
			}
		}
	}
	s.seq++
	l := &lock{token: "urn:uuid:davtest-lock-" + strconv.FormatInt(s.seq, 10), path: p, depth: depth, timeout: parseTimeout(r.Header.Get("Timeout"))}
	if o := e.child("DAV:", "owner"); o != nil {
		l.owner = o.Inner
	}
	s.locks[p] = l
	s.lockReply(w, l, code)
}

func (s *Server) unlock(w http.ResponseWriter, r *http.Request, p string) {
	tok := strings.Trim(strings.TrimSpace(r.Header.Get("Lock-Token")), "<>")
	if s.find(p) != nil {
		p = s.key(p)
	}
	l := s.covering(p)
	if l == nil || l.token != tok {
		davError(w, http.StatusConflict, dav("lock-token-matches-request-uri"))
		return
	}
	delete(s.locks, l.path)
	w.WriteHeader(http.StatusNoContent)
}
