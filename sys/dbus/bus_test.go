package dbus

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"net"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/internal/testutil"
)

// startBus runs a private session bus for the test and points
// DBUS_SESSION_BUS_ADDRESS at it.
func startBus(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		t.Skip("no dbus-daemon")
	}
	// The stock session configuration creates $XDG_RUNTIME_DIR/dbus-1, and
	// GLib tools on the bus may create $XDG_RUNTIME_DIR/dconf: keep both in
	// the test's own directory (#172).
	rt := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", rt)
	sock := filepath.Join(rt, "bus")
	daemon := exec.Command("dbus-daemon", "--session", "--nofork", "--address=unix:path="+sock)
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { daemon.Process.Kill(); daemon.Wait() })
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+sock)
	for i := 0; ; i++ {
		if c, err := Dial(); err == nil {
			c.Close()
			return sock
		}
		if i == 100 {
			t.Fatal("dbus-daemon didn't come up")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// readUntil reads c's messages until one satisfies ok.
func readUntil(t *testing.T, c *Conn, what string, ok func(*Message) bool) *Message {
	t.Helper()
	c.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	defer c.conn.SetReadDeadline(time.Time{})
	for {
		m, err := c.Read()
		if err != nil {
			t.Fatalf("waiting for %s: %v", what, err)
		}
		if ok(m) {
			return m
		}
	}
}

func dial(t *testing.T) *Conn {
	t.Helper()
	c, err := Dial()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func TestAddressErrors(t *testing.T) {
	for _, a := range []string{"", "tcp:host=localhost,port=1", "unix:tmpdir=/tmp", "unix", "nonce-tcp:host=x;launchd:env=Y"} {
		if _, _, err := ParseAddress(a); err == nil {
			t.Errorf("ParseAddress(%q) succeeded", a)
		}
	}
	// A broken escape stays as it is rather than being dropped.
	if _, got, _ := ParseAddress("unix:path=/a%zzb%2"); got != "/a%zzb%2" {
		t.Errorf("bad escapes gave %q", got)
	}
	if _, got, _ := ParseAddress("unix:guid=1,path=/x%2Cy"); got != "/x,y" {
		t.Errorf("escaped comma gave %q", got)
	}

	// Without the variable the bus is at $XDG_RUNTIME_DIR/bus.
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/4242")
	if n, a, err := SessionBusAddress(); err != nil || n != "unix" || a != "/run/user/4242/bus" {
		t.Errorf("fallback address %q %q %v", n, a, err)
	}
	t.Setenv("XDG_RUNTIME_DIR", "")
	if _, _, err := SessionBusAddress(); err == nil {
		t.Error("an address with neither variable set")
	}
	if _, err := Dial(); err == nil {
		t.Error("Dial with no session bus")
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+filepath.Join(t.TempDir(), "none"))
	if _, err := Dial(); err == nil {
		t.Error("Dial to a socket that isn't there")
	}
}

// A server that refuses the authentication, or hangs up during it, is an
// error and not a hang.
func TestDialRejected(t *testing.T) {
	for name, answer := range map[string]string{
		"rejected": "REJECTED EXTERNAL\r\n",
		"hangs up": "",
		"garbage":  "HTTP/1.1 400 Bad Request\r\n",
	} {
		t.Run(name, func(t *testing.T) {
			sock := filepath.Join(t.TempDir(), "s")
			l, err := net.Listen("unix", sock)
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			go func() {
				c, err := l.Accept()
				if err != nil {
					return
				}
				defer c.Close()
				bufio.NewReader(c).ReadString('\n')
				c.Write([]byte(answer))
			}()
			start := time.Now()
			if c, err := DialAddr("unix", sock); err == nil {
				c.Close()
				t.Error("DialAddr succeeded")
			}
			if d := time.Since(start); d > testutil.Scale(3*time.Second) {
				t.Errorf("took %v", d)
			}
		})
	}
}

// A server that accepts the authentication and then closes fails Dial at
// the Hello.
func TestDialNoHello(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "s")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		r := bufio.NewReader(c)
		r.ReadString('\n')
		c.Write([]byte("OK 1234deadbeef\r\n"))
		r.ReadString('\n') // BEGIN
	}()
	if c, err := DialAddr("unix", sock); err == nil {
		c.Close()
		t.Error("DialAddr succeeded without a Hello reply")
	}
}

// Two connections on a real bus: a call with arguments, its reply, an
// error reply, and a signal the receiver asked for.
func TestCallReplySignal(t *testing.T) {
	startBus(t)
	server, client := dial(t), dial(t)
	if !strings.HasPrefix(server.Name, ":") || !strings.HasPrefix(client.Name, ":") || server.Name == client.Name {
		t.Fatalf("unique names %q and %q", server.Name, client.Name)
	}

	const name, path, iface = "win.radon.Test", "/win/radon/Test", "win.radon.Test.Iface"
	serial, err := server.Call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "RequestName", "su",
		func(m *Msg) { m.Str(name); m.U32(4) }, false)
	if err != nil {
		t.Fatal(err)
	}
	owned := readUntil(t, server, "RequestName", func(m *Message) bool { return m.ReplySerial == serial })
	if owned.Type != MethodReturn || owned.Sig != "u" || owned.Decoder().U32() != 1 {
		t.Fatalf("RequestName answered %+v", owned)
	}

	// A call whose arguments need every kind of padding.
	call, err := client.Call(name, path, iface, "Echo", "ysuas", func(m *Msg) {
		m.Byte(7)
		m.Str("héllo")
		m.U32(0xdeadbeef)
		m.Array(4, func() { m.Str("a"); m.Str("bcd") })
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	got := readUntil(t, server, "the call", func(m *Message) bool { return m.Type == MethodCall && m.Member == "Echo" })
	if got.Path != path || got.Iface != iface || got.Sig != "ysuas" || got.Sender != client.Name || got.Serial != call {
		t.Errorf("call arrived as %+v", got)
	}
	d := got.Decoder()
	if b := d.byte(); b != 7 {
		t.Errorf("byte %d", b)
	}
	if s := d.Str(); s != "héllo" {
		t.Errorf("string %q", s)
	}
	if u := d.U32(); u != 0xdeadbeef {
		t.Errorf("uint32 %#x", u)
	}
	if n := d.U32(); n == 0 {
		t.Error("empty array")
	}
	if a, b := d.Str(), d.Str(); a != "a" || b != "bcd" || d.Err != nil {
		t.Errorf("array %q %q %v", a, b, d.Err)
	}

	if err := server.Reply(got, "sv", func(m *Msg) { m.Str("ok"); m.Sig("d"); m.U64(math.Float64bits(1.5)) }); err != nil {
		t.Fatal(err)
	}
	ret := readUntil(t, client, "the reply", func(m *Message) bool { return m.ReplySerial == call })
	if ret.Type != MethodReturn || ret.Sig != "sv" || ret.Sender != server.Name {
		t.Fatalf("reply %+v", ret)
	}
	d = ret.Decoder()
	if s := d.Str(); s != "ok" {
		t.Errorf("reply string %q", s)
	}
	if v, err := d.Variant(); err != nil || v != 1.5 {
		t.Errorf("reply variant %v %v", v, err)
	}

	// An error reply names the error and the call it answers.
	call, _ = client.Call(name, path, iface, "Nope", "", nil, false)
	got = readUntil(t, server, "the second call", func(m *Message) bool { return m.Type == MethodCall && m.Member == "Nope" })
	if got.Sig != "" || len(got.Body) != 0 {
		t.Errorf("empty call carries %q %v", got.Sig, got.Body)
	}
	if err := server.ReplyError(got, "win.radon.Test.Error.Nope"); err != nil {
		t.Fatal(err)
	}
	if e := readUntil(t, client, "the error", func(m *Message) bool { return m.ReplySerial == call }); e.Type != Error {
		t.Errorf("error reply came as %+v", e)
	}

	// A call to a name nobody owns is answered by the bus with an error.
	call, _ = client.Call("win.radon.Nobody", path, iface, "X", "", nil, false)
	if e := readUntil(t, client, "the bus's error", func(m *Message) bool { return m.ReplySerial == call }); e.Type != Error {
		t.Errorf("call to nobody answered with %+v", e)
	}

	// Signals arrive once matched, with their arguments.
	if err := client.AddMatch("type='signal',interface='" + iface + "'"); err != nil {
		t.Fatal(err)
	}
	// AddMatch has no reply; a round trip makes sure the bus has it.
	ping, _ := client.Call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "GetId", "", nil, false)
	readUntil(t, client, "GetId", func(m *Message) bool { return m.ReplySerial == ping })
	if err := server.Emit(path, iface, "Changed", "si", func(m *Msg) { m.Str("key"); m.U32(uint32(0xffffffff)) }); err != nil {
		t.Fatal(err)
	}
	sig := readUntil(t, client, "the signal", func(m *Message) bool { return m.Type == Signal && m.Member == "Changed" })
	d = sig.Decoder()
	if sig.Path != path || sig.Iface != iface || d.Str() != "key" || int32(d.U32()) != -1 {
		t.Errorf("signal %+v", sig)
	}
}

// Drain reads until the connection closes, and sends fail afterwards.
func TestDrainAndClose(t *testing.T) {
	startBus(t)
	c := dial(t)
	done := make(chan struct{})
	go func() { c.Drain(); close(done) }()
	if _, err := c.Call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "GetId", "", nil, false); err != nil {
		t.Fatal(err)
	}
	c.Close()
	select {
	case <-done:
	case <-time.After(testutil.Scale(5 * time.Second)):
		t.Fatal("Drain didn't end with the connection")
	}
	if _, err := c.Call("org.freedesktop.DBus", "/", "org.freedesktop.DBus", "GetId", "", nil, false); err == nil {
		t.Error("Call on a closed connection succeeded")
	}
}

// reader makes a Conn that reads b.
func reader(b []byte) *Conn { return &Conn{r: bufio.NewReader(bytes.NewReader(b))} }

// message builds a message's bytes in the byte order bo.
func message(bo binary.AppendByteOrder, typ byte, serial uint32, fields, body []byte) []byte {
	b := []byte{'l', typ, 0, 1}
	if bo == binary.BigEndian {
		b[0] = 'B'
	}
	b = bo.AppendUint32(b, uint32(len(body)))
	b = bo.AppendUint32(b, serial)
	b = bo.AppendUint32(b, uint32(len(fields)))
	b = append(b, fields...)
	for len(b)%8 != 0 {
		b = append(b, 0)
	}
	return append(b, body...)
}

// Read takes messages in either byte order and refuses malformed and
// oversized ones without allocating what they claim.
func TestReadMalformed(t *testing.T) {
	// REPLY_SERIAL (5, u) = 9 and SENDER (7, s) = ":1.5", big endian.
	fields := []byte{5, 1, 'u', 0, 0, 0, 0, 9}
	fields = append(fields, 7, 1, 's', 0, 0, 0, 0, 4, ':', '1', '.', '5', 0)
	body := []byte{0, 0, 0, 2, 'h', 'i', 0}
	m, err := reader(message(binary.BigEndian, MethodReturn, 77, fields, body)).Read()
	if err != nil {
		t.Fatal(err)
	}
	if m.Type != MethodReturn || m.Serial != 77 || m.ReplySerial != 9 || m.Sender != ":1.5" {
		t.Errorf("big-endian message %+v", m)
	}
	if s := m.Decoder().Str(); s != "hi" {
		t.Errorf("big-endian body %q", s)
	}

	good := message(binary.LittleEndian, Signal, 1, nil, nil)
	if _, err := reader(good).Read(); err != nil {
		t.Errorf("empty message: %v", err)
	}
	for n := range len(good) {
		if _, err := reader(good[:n]).Read(); err == nil {
			t.Errorf("%d of %d bytes read as a message", n, len(good))
		}
	}

	bad := append([]byte(nil), good...)
	bad[0] = 'x'
	if _, err := reader(bad).Read(); err == nil || !strings.Contains(err.Error(), "endianness") {
		t.Errorf("bad endianness: %v", err)
	}
	huge := append([]byte(nil), good...)
	binary.LittleEndian.PutUint32(huge[4:], 0xfffffff0) // body length
	if _, err := reader(huge).Read(); err == nil || !strings.Contains(err.Error(), "too big") {
		t.Errorf("huge body: %v", err)
	}
	huge = append([]byte(nil), good...)
	binary.LittleEndian.PutUint32(huge[12:], maxFields+8) // fields length
	if _, err := reader(huge).Read(); err == nil || !strings.Contains(err.Error(), "too big") {
		t.Errorf("huge fields: %v", err)
	}
	// Over MaxMessage but within the protocol's limit: Read skips what
	// the message claims, and here finds the stream ends first.
	huge = append([]byte(nil), good...)
	binary.LittleEndian.PutUint32(huge[12:], DefaultMaxMessage+8) // fields length
	if _, err := reader(huge).Read(); err != io.ErrUnexpectedEOF {
		t.Errorf("truncated oversized fields: %v", err)
	}
	// A field whose variant is of a type Read doesn't know.
	if _, err := reader(message(binary.LittleEndian, Signal, 1, []byte{9, 1, 'z', 0, 0, 0, 0, 0}, nil)).Read(); err == nil {
		t.Error("unknown field type accepted")
	}
	// A truncated field.
	if _, err := reader(message(binary.LittleEndian, Signal, 1, []byte{1, 1, 'o', 0, 200, 0, 0, 0}, nil)).Read(); err == nil {
		t.Error("truncated field accepted")
	}
}

// Every reader gives a zero value and sets Err on short data, and stays
// failed.
func TestDecoderShort(t *testing.T) {
	for name, read := range map[string]func(*Decoder){
		"U32":   func(d *Decoder) { d.U32() },
		"F64":   func(d *Decoder) { d.F64() },
		"Str":   func(d *Decoder) { d.Str() },
		"Sig":   func(d *Decoder) { d.Sig() },
		"byte":  func(d *Decoder) { d.byte() },
		"Align": func(d *Decoder) { d.pos = 1; d.Align(8) },
	} {
		d := &Decoder{bo: binary.LittleEndian}
		read(d)
		if d.Err == nil {
			t.Errorf("%s on no data: no error", name)
		}
	}
	// A string whose length runs past the data, or lacks its NUL. Lengths
	// near 2^31 overflowed int on 32-bit platforms and panicked.
	for _, b := range [][]byte{{5, 0, 0, 0, 'a', 'b'}, {2, 0, 0, 0, 'a', 'b'}, {0xff, 0xff, 0xff, 0xff, 'a', 0},
		{0xff, 0xff, 0xff, 0x7f, 'a', 0}, {0xfc, 0xff, 0xff, 0x7f, 'a', 0}} {
		d := &Decoder{b: b, bo: binary.LittleEndian}
		if s := d.Str(); s != "" || d.Err == nil {
			t.Errorf("% x: read %q, err %v", b, s, d.Err)
		}
		if d.U32() != 0 {
			t.Errorf("% x: read on after failing", b)
		}
	}
	d := &Decoder{b: []byte{3, 'a', 'b'}, bo: binary.LittleEndian}
	if s := d.Sig(); s != "" || d.Err == nil {
		t.Errorf("short signature: %q %v", s, d.Err)
	}
}

func TestVariantTypes(t *testing.T) {
	enc := func(f func(*Msg)) *Decoder {
		var m Msg
		f(&m)
		return &Decoder{b: m.b, bo: binary.LittleEndian}
	}
	for name, c := range map[string]struct {
		d    *Decoder
		want any
	}{
		"string":    {enc(func(m *Msg) { m.Sig("s"); m.Str("x") }), "x"},
		"path":      {enc(func(m *Msg) { m.Sig("o"); m.Str("/a/b") }), "/a/b"},
		"signature": {enc(func(m *Msg) { m.Sig("g"); m.Sig("a{sv}") }), "a{sv}"},
		"uint32":    {enc(func(m *Msg) { m.Sig("u"); m.U32(5) }), uint32(5)},
		"int32":     {enc(func(m *Msg) { m.Sig("i"); m.U32(0xfffffffe) }), int32(-2)},
		"true":      {enc(func(m *Msg) { m.Sig("b"); m.U32(1) }), true},
		"false":     {enc(func(m *Msg) { m.Sig("b"); m.U32(0) }), false},
		"byte":      {enc(func(m *Msg) { m.Sig("y"); m.Byte(200) }), byte(200)},
		"double":    {enc(func(m *Msg) { m.Sig("d"); m.U64(math.Float64bits(-0.25)) }), -0.25},
	} {
		if v, err := c.d.Variant(); err != nil || v != c.want {
			t.Errorf("%s: %v (%T) %v, want %v", name, v, v, err, c.want)
		}
	}
	// Variants in variants are followed, but not without end.
	deep := enc(func(m *Msg) {
		for range 100 {
			m.Sig("v")
		}
		m.Sig("u")
		m.U32(1)
	})
	if _, err := deep.Variant(); err == nil || !strings.Contains(err.Error(), "deep") {
		t.Errorf("100 nested variants: %v", err)
	}
	for _, sig := range []string{"", "z", "a", "a{vs}", "()", "(s", "ss", "a{s}"} {
		if _, err := enc(func(m *Msg) { m.Sig(sig); m.U64(0) }).Variant(); err == nil {
			t.Errorf("variant of type %q accepted", sig)
		}
	}
}

// What Msg writes is laid out as the D-Bus wire format says.
func TestMsgLayout(t *testing.T) {
	var m Msg
	m.Byte(1)
	m.U32(2)
	m.Str("abc")
	m.U64(3)
	m.Sig("s")
	m.Array(8, func() { m.U64(4) })
	want := []byte{
		1, 0, 0, 0, // byte, padding to 4
		2, 0, 0, 0, // uint32
		3, 0, 0, 0, 'a', 'b', 'c', 0, // string
		3, 0, 0, 0, 0, 0, 0, 0, // uint64 (already aligned)
		1, 's', 0, 0, // signature, padding to 4
		8, 0, 0, 0, // array length: counts the elements, not the padding before them
		4, 0, 0, 0, 0, 0, 0, 0,
	}
	if !bytes.Equal(m.b, want) {
		t.Errorf("layout\n got % x\nwant % x", m.b, want)
	}
	var e Msg
	e.Byte(9)
	e.Array(8, func() {})
	if want := []byte{9, 0, 0, 0, 0, 0, 0, 0}; !bytes.Equal(e.b, want) {
		t.Errorf("empty array % x, want % x", e.b, want)
	}
}

// FuzzRead reads hostile messages, headers included, and decodes their
// bodies: nothing may panic, and a message's values must fit its size.
func FuzzRead(f *testing.F) {
	fields := []byte{5, 1, 'u', 0, 0, 0, 0, 9}
	fields = append(fields, 7, 1, 's', 0, 0, 0, 0, 4, ':', '1', '.', '5', 0)
	f.Add(message(binary.BigEndian, MethodReturn, 77, fields, []byte{0, 0, 0, 2, 'h', 'i', 0}))
	f.Add(message(binary.LittleEndian, Signal, 1, []byte{8, 1, 'g', 0, 5, 'a', '{', 's', 'v', '}', 0}, []byte{0, 0, 0, 0, 0, 0, 0, 0}))
	f.Add(message(binary.LittleEndian, Signal, 1, []byte{8, 1, 'g', 0, 2, 'a', 'v', 0}, []byte{4, 0, 0, 0, 1, 'y', 0, 7}))
	f.Fuzz(func(t *testing.T, b []byte) {
		c := &Conn{r: bufio.NewReader(bytes.NewReader(b)), fds: &fdQueue{}}
		for {
			m, err := c.Read()
			if err != nil {
				return
			}
			m.Values()
			m.Decoder().Str()
		}
	})
}
