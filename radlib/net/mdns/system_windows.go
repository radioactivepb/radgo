package mdns

import (
	"encoding/binary"
	"net"
	"sync"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// Windows' DNS Client service speaks mDNS for programs: DnsStartMulticastQuery
// (dnsapi.dll, Windows 10 1809 and later) sends a query at growing intervals
// and reports every message about it, goodbyes included. It has a firewall
// rule of its own. A program with a socket on port 5353 has none at first:
// the firewall lets replies to its queries in for a few seconds, and drops
// what devices announce later.
//
// DnsServiceBrowse of the same library is built on it and tells less.

var (
	dnsapi                     = win32.NewDLL("dnsapi.dll")
	procStartMulticast         = dnsapi.Proc("DnsStartMulticastQuery")
	procStopMulticast          = dnsapi.Proc("DnsStopMulticastQuery")
	procDnsFree                = dnsapi.Proc("DnsFree")
	dnsFreeRecordList  uintptr = 1
)

// dnsRecord is DNS_RECORDW. data is a union of which only the part that
// the type needs exists.
type dnsRecord struct {
	next     *dnsRecord
	name     *uint16
	rtype    uint16
	dataLen  uint16
	flags    uint32
	ttl      uint32
	reserved uint32
	data     [0]uintptr
}

type dnsSRVData struct {
	target                 *uint16
	priority, weight, port uint16
}

type dnsTXTData struct {
	count   uint32
	strings [0]*uint16
}

// dnsQueryResult is DNS_QUERY_RESULT.
type dnsQueryResult struct {
	version  uint32
	status   int32
	options  uint64
	records  *dnsRecord
	reserved uintptr
}

// mdnsQueryRequest is MDNS_QUERY_REQUEST.
type mdnsQueryRequest struct {
	version        uint32
	refCount       uint32
	query          *uint16
	queryType      uint16
	options        uint64
	interfaceIndex uint32
	callback       uintptr
	context        uintptr
	answerReceived int32
	resendCount    uint32
	_              uint32 // the 32-bit structure is aligned to 8
}

// mdnsQueryHandle is MDNS_QUERY_HANDLE.
type mdnsQueryHandle struct {
	name         [256]uint16
	rtype        uint16
	subscription uintptr
	wnf          uintptr
	stateName    [2]uint32
}

// sysQuery is one running query. Windows keeps pointers into it until it
// is stopped.
type sysQuery struct {
	link *sysLink
	name *uint16
	req  mdnsQueryRequest
	h    mdnsQueryHandle
}

// The callback is made once (syscall.NewCallback slots are never freed);
// its context is a key into sysQueries, which also keeps the queries
// alive.
var (
	sysCallback  = sync.OnceValue(func() uintptr { return syscall.NewCallback(multicastAnswer) })
	sysQueriesMu sync.Mutex
	sysQueries           = map[uintptr]*sysQuery{}
	nextSysQuery uintptr = 1
)

// sysLink is the system of one call.
type sysLink struct {
	service string
	ifs     []uint32
	out     chan<- *message
	running map[question][]*sysQuery
}

func openSystem(ifs []net.Interface, service string, out chan<- *message) system {
	for _, p := range []*win32.Proc{procStartMulticast, procStopMulticast, procDnsFree} {
		if p.Find() != nil {
			return nil
		}
	}
	// Where mDNS is switched off in Windows, its service is no help.
	for _, key := range []string{`SYSTEM\CurrentControlSet\Services\Dnscache\Parameters`, `SOFTWARE\Policies\Microsoft\Windows NT\DNSClient`} {
		if v, err := win32.RegDWORD(win32.HKEY_LOCAL_MACHINE, key, "EnableMDNS"); err == nil && v == 0 {
			return nil
		}
	}
	s := &sysLink{service: service, ifs: []uint32{0}, out: out, running: map[question][]*sysQuery{}}
	if ifs != nil {
		s.ifs = nil
		for _, ifi := range ifs {
			s.ifs = append(s.ifs, uint32(ifi.Index))
		}
	}
	return s
}

func (s *sysLink) ask(q question) error {
	text, ok := toSystemName(q.name)
	if !ok {
		q = question{name: s.service, qtype: typePTR}
		text, _ = toSystemName(q.name)
	}
	if s.running[q] != nil {
		return nil
	}
	name, err := syscall.UTF16PtrFromString(text)
	if err != nil {
		return err
	}
	err = net.ErrClosed // for no interface
	for _, i := range s.ifs {
		sq := &sysQuery{link: s, name: name}
		var e error
		if e = sq.start(q.qtype, i); e == nil {
			s.running[q] = append(s.running[q], sq)
		} else {
			err = e
		}
	}
	if s.running[q] != nil {
		return nil
	}
	return err
}

func (s *sysLink) can(q question) bool {
	_, ok := toSystemName(q.name)
	return ok
}

func (s *sysLink) renew(q question) {
	s.drop(q)
	s.ask(q)
}

func (s *sysLink) drop(q question) {
	for _, sq := range s.running[q] {
		sq.stop()
	}
	delete(s.running, q)
}

func (s *sysLink) close() {
	for q := range s.running {
		s.drop(q)
	}
}

func (sq *sysQuery) start(rtype uint16, ifindex uint32) error {
	sysQueriesMu.Lock()
	id := nextSysQuery
	nextSysQuery++
	sysQueries[id] = sq
	sysQueriesMu.Unlock()
	sq.req = mdnsQueryRequest{version: 1, query: sq.name, queryType: rtype, interfaceIndex: ifindex, callback: sysCallback(), context: id}
	r, _, _ := procStartMulticast.Call(uintptr(unsafe.Pointer(&sq.req)), uintptr(unsafe.Pointer(&sq.h)))
	if r != 0 {
		sysQueriesMu.Lock()
		delete(sysQueries, id)
		sysQueriesMu.Unlock()
		return syscall.Errno(r)
	}
	return nil
}

func (sq *sysQuery) stop() {
	// The last callback, ERROR_CANCELLED, comes before this returns. After
	// an error the query may still run, so it stays in sysQueries.
	if r, _, _ := procStopMulticast.Call(uintptr(unsafe.Pointer(&sq.h))); r == 0 {
		sysQueriesMu.Lock()
		delete(sysQueries, sq.req.context)
		sysQueriesMu.Unlock()
	}
}

// multicastAnswer is the MDNS_QUERY_CALLBACK. It runs on a thread of
// Windows' pool and must not block: stop may wait for it.
func multicastAnswer(context uintptr, h *mdnsQueryHandle, res *dnsQueryResult) uintptr {
	if res == nil || res.records == nil {
		return 0
	}
	sysQueriesMu.Lock()
	sq := sysQueries[context]
	sysQueriesMu.Unlock()
	if sq != nil && res.status == 0 {
		m := &message{response: true}
		for r := res.records; r != nil && len(m.answers) < maxRecords; r = r.next {
			if rec, ok := r.record(sq.link.service); ok {
				m.answers = append(m.answers, rec)
			}
		}
		select {
		case sq.link.out <- m:
		default: // full: lost, as from a socket
		}
	}
	procDnsFree.Call(uintptr(unsafe.Pointer(res.records)), dnsFreeRecordList)
	res.records = nil
	return 0
}

// record copies r; ok is false for a type that nobody here reads.
func (r *dnsRecord) record(service string) (rec record, ok bool) {
	if r.name == nil {
		return record{}, false
	}
	rec = record{rawName: systemName(win32.UTF16PtrToString(r.name), service), rtype: r.rtype, class: classIN, ttl: r.ttl, sect: sectAnswer}
	rec.name = asciiLower(rec.rawName)
	p := unsafe.Pointer(&r.data)
	switch r.rtype {
	case typeA:
		if r.dataLen < 4 {
			return record{}, false
		}
		rec.data = append(rec.data, (*[4]byte)(p)[:]...)
	case typeAAAA:
		if r.dataLen < 16 {
			return record{}, false
		}
		rec.data = append(rec.data, (*[16]byte)(p)[:]...)
	case typePTR:
		t := *(**uint16)(p)
		if t == nil {
			return record{}, false
		}
		rec.target = systemName(win32.UTF16PtrToString(t), service)
	case typeSRV:
		d := (*dnsSRVData)(p)
		if d.target == nil {
			return record{}, false
		}
		rec.target, rec.port = systemName(win32.UTF16PtrToString(d.target), service), d.port
		for _, v := range []uint16{d.priority, d.weight, d.port} {
			rec.data = binary.BigEndian.AppendUint16(rec.data, v)
		}
	case typeTXT:
		d := (*dnsTXTData)(p)
		for _, t := range unsafe.Slice((**uint16)(unsafe.Pointer(&d.strings)), d.count) {
			if t == nil || len(rec.txt) == maxTXT {
				continue
			}
			if s := win32.UTF16PtrToString(t); s != "" {
				rec.txt = append(rec.txt, s)
			}
		}
	default:
		return record{}, false
	}
	return rec, true
}
