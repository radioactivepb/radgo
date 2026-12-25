// Package instance keeps a program to one running instance per user and
// lets later launches talk to it: the usual behaviour of desktop apps,
// where opening a file or a link while the app runs hands it to the
// window already open instead of starting a second copy.
//
// The first instance holds a lock and listens on a Unix socket in the
// user's runtime directory. A later launch finds the lock taken, sends
// its arguments, working directory and activation token to the first
// one, waits for its reply and exits:
//
//	inst, err := instance.Start("org.example.App", os.Args[1:])
//	if errors.Is(err, instance.ErrRunning) {
//		os.Exit(0) // the running instance got our arguments
//	}
//	if err != nil { log.Fatal(err) }
//	defer inst.Close()
//	go func() {
//		for msg := range inst.Messages() {
//			openFiles(msg.Dir, msg.Args)
//			raiseWindow(msg.ActivationToken)
//			msg.Reply(nil)
//		}
//	}()
//
// Messages can also carry arbitrary Data and get a reply, so the same
// channel serves a command-line remote control (Call).
//
// The lock is on a file next to the socket (flock, or LockFileEx on
// Windows), and the system drops it when the process ends, so a crashed
// instance never leaves the program unable to start.
//
// # Programs with a loop of their own
//
// A program that hands messages to its own loop, such as a window's,
// should call Reply only once it has acted on a message, and call
// RequireReply so that a hung loop is not answered for. When that loop
// has ended, it calls StopListening, then saves, then calls Close. A
// later launch whose message was not acted on then waits for the lock and
// runs in its place, so the file the user opened is not lost. Start waits
// 30 seconds; when saving takes longer, it returns an error.
//
// # Windows
//
// Windows is supported from 0.4 on; before, Lock and Start returned
// errors.ErrUnsupported there. The files are in radgo\instance in the
// user's LocalAppData folder (as Windows names it, not the variable),
// which other users without administrator rights cannot open; when it
// can't be found or used, Lock and Call return an error. The folder is the
// same in all of the user's sessions, so there is one instance per user: a
// launch in a remote desktop session hands its arguments to an instance in
// another session, whose window does not show in this one. The socket is a
// Unix socket too, which Windows has since version 1803. Call and Send
// also give the running instance the right to bring its window to the
// front, which Windows grants only to the program the user started last.
// When the profile folder's path is too long for a socket (103 bytes in
// UTF-8, name included), its 8.3 name is used; where the drive has none,
// Lock and Call return an error that says so.
//
// Windows gives a copy installed as a package (MSIX) folders of its own
// for new files, so it and a normal copy may not find each other: use two
// IDs when both can be installed.
//
// From 0.5 a copy that runs as administrator ("Run as administrator")
// is apart from the user's normal copies: it has a lock and a socket of
// its own, so there is one instance of each, and neither hands the other
// anything. So a normal copy started while the elevated one runs does not
// reach it, and runs by itself, and Call and Send from an elevated
// terminal do not reach a normal copy. The elevated copy's files are in a
// folder in Program Files, radgo-elevated- and a number for the user, that
// only Administrators and SYSTEM can open; it stays when the program is
// uninstalled. A service account
// that may not write there uses its LocalAppData folder. Another account
// that counts as elevated but may not write there, such as an elevated
// member of Backup Operators, gets an error from Lock.
//
// Where User Account Control is off, and for the built-in Administrator
// account as Windows sets it up, every program counts as elevated, so a
// copy from 0.4 and one from 0.5 do not find each other there. Elevated
// 32-bit and 64-bit builds of one program do not find each other on
// 64-bit Windows. In a folder given as Options.Dir the names differ too,
// but the folder protects the elevated copy only if normal programs
// cannot write to it.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package instance

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/internal/privilege"
	"git.radon.win/radon/radgo/radlib/sys/dirs"
)

// Errors.
var (
	// ErrRunning is returned by Lock when another instance holds the
	// lock, and by Start when that instance has the arguments.
	ErrRunning = errors.New("instance: another instance is running")
	// ErrNotRunning is matched (errors.Is) by the error Send and Call
	// return when no instance can be reached, or when it closes the
	// connection without an answer, as one that is quitting does.
	ErrNotRunning = errors.New("instance: no instance is running")
)

// Message is what a later launch sends to the running instance.
type Message struct {
	Args []string `json:"args,omitempty"`
	// Dir is the sender's working directory, for resolving relative
	// paths in Args.
	Dir string `json:"dir,omitempty"`
	// ActivationToken is the sender's XDG_ACTIVATION_TOKEN (or
	// DESKTOP_STARTUP_ID on X11), which a Wayland program needs to raise
	// its window when asked to by another launch.
	ActivationToken string `json:"token,omitempty"`
	// Data is free for the program's own use.
	Data []byte `json:"data,omitempty"`

	reply chan<- []byte
	once  *sync.Once
}

// Reply answers the message; the sender's Call returns data. A message
// not answered within 25 seconds, or by the time the instance closes,
// gets an empty reply, unless the instance has RequireReply.
// Answering more than once does nothing, and so
// does answering after StopListening.
func (m *Message) Reply(data []byte) {
	if m.reply == nil {
		return
	}
	m.once.Do(func() { m.reply <- data })
}

// wireMessage is a Message as it is sent. JSON holds only valid UTF-8, and
// file names on Unix are any bytes, so arguments and a directory that are
// not valid UTF-8 are sent as bytes too. A receiver from before 0.4 ignores
// those and sees U+FFFD in place of the invalid bytes.
type wireMessage struct {
	Message
	RawArgs [][]byte `json:"raw_args,omitempty"` // all of Args, or none
	RawDir  []byte   `json:"raw_dir,omitempty"`
}

func encodeMessage(m Message) ([]byte, error) {
	w := wireMessage{Message: m}
	if slices.ContainsFunc(m.Args, func(a string) bool { return !utf8.ValidString(a) }) {
		for _, a := range m.Args {
			w.RawArgs = append(w.RawArgs, []byte(a))
		}
	}
	if !utf8.ValidString(m.Dir) {
		w.RawDir = []byte(m.Dir)
	}
	return json.Marshal(w)
}

func decodeMessage(b []byte) (*Message, error) {
	var w wireMessage
	if err := json.Unmarshal(b, &w); err != nil {
		return nil, err
	}
	m := &w.Message
	if len(w.RawArgs) > 0 {
		m.Args = make([]string, len(w.RawArgs))
		for i, a := range w.RawArgs {
			m.Args[i] = string(a)
		}
	}
	if len(w.RawDir) > 0 {
		m.Dir = string(w.RawDir)
	}
	return m, nil
}

// Options configure Lock.
type Options struct {
	// Dir holds the lock and socket. Empty means the user's runtime
	// directory (XDG_RUNTIME_DIR when it belongs to this user and nobody
	// else can write to it, or a private directory in the temporary
	// directory), and on Windows a folder in the user's
	// LocalAppData folder, or under Program Files for a copy that runs as
	// administrator. Whoever can write to Dir can talk to the
	// instance and read what later launches send it, so a directory you
	// set here must be private to the user (dirs.EnsurePrivate checks
	// that on Unix, and nothing does on Windows). A Windows program
	// that may run as administrator should leave it empty, or give the
	// elevated copy a folder that only administrators can write to.
	Dir string
}

// Instance is the running, primary instance.
type Instance struct {
	lock     *os.File
	ln       net.Listener
	sock     string
	messages chan *Message
	wg       sync.WaitGroup
	stopping sync.Once
	closing  sync.Once
	done     chan struct{} // closed when the instance stops listening
	// quiet, set before done is closed, says that StopListening closed
	// it: messages without a reply then get no answer at all.
	quiet bool
	// mustReply is set by RequireReply.
	mustReply atomic.Bool
}

// paths returns the lock and socket paths for id. Socket paths are
// limited to about 100 bytes, so long IDs are hashed, and if the directory
// is too long as well, the files move to a short private directory.
func paths(id string, o *Options) (lock, sock string, err error) {
	if id == "" {
		return "", "", errors.New("instance: empty ID")
	}
	dir := ""
	if o != nil {
		dir = o.Dir
	}
	if dir == "" {
		dir, err = userDir()
		if err != nil {
			return "", "", fmt.Errorf("instance: no safe runtime directory: %w", err)
		}
	}
	name := id
	// 100, not maxSockPath: the names v1.0 chose must stay the same, so
	// that launches of older and newer builds still find each other.
	if len(filepath.Join(dir, name+".sock")) > 100 || filepath.Base(name) != name ||
		runtime.GOOS == "windows" && strings.ContainsAny(name, `<>:"/\|?*`) {
		sum := sha256.Sum256([]byte(id))
		name = "instance-" + hex.EncodeToString(sum[:12])
	}
	if elevated() {
		// A name of its own, also in a folder given as Options.Dir, so
		// that an elevated copy and a normal one never meet. It comes
		// after the choice above, which would give both the same name.
		sum := sha256.Sum256([]byte(id))
		name = "elevated-" + hex.EncodeToString(sum[:12])
	}
	if runtime.GOOS == "windows" && len(filepath.Join(dir, name+".sock")) > maxSockPath {
		// A long user name, or one whose letters take several bytes each.
		// The folder's 8.3 name is plain ASCII, but a drive may have none.
		dir = shortName(dir)
		if p := filepath.Join(dir, name+".sock"); len(p) > maxSockPath {
			return "", "", fmt.Errorf("instance: socket path %q is longer than the %d bytes sockets allow; set Options.Dir to a shorter folder", p, maxSockPath)
		}
	}
	if len(filepath.Join(dir, name+".sock")) > maxSockPath {
		// The directory itself is too long (on macOS TMPDIR is
		// /var/folders/xx/<28 characters>/T/, and a test or app may add
		// more). Move both files to a short directory that only this
		// user can use. The name also covers dir, so two different
		// directories (or two users' Options) never share a lock.
		sum := sha256.Sum256([]byte(dir + "\x00" + id))
		name = "i-" + hex.EncodeToString(sum[:10])
		short := shortDir()
		if short == "" {
			return "", "", errors.New("instance: socket path too long and no short directory")
		}
		// EnsurePrivate creates it with mode 0700 and refuses a
		// directory another user made first (the name is predictable).
		short, err = dirs.EnsurePrivate(short)
		if err != nil {
			return "", "", fmt.Errorf("instance: no safe short runtime directory: %w", err)
		}
		dir = short
		if len(filepath.Join(dir, name+".sock")) > maxSockPath {
			return "", "", fmt.Errorf("instance: socket path %q is longer than the %d bytes sockets allow", filepath.Join(dir, name+".sock"), maxSockPath)
		}
	}
	return filepath.Join(dir, name+".lock"), filepath.Join(dir, name+".sock"), nil
}

// maxSockPath is the longest socket path we use. sun_path holds 104 bytes
// on macOS and the BSDs and 108 on Linux, including the final NUL, so 103
// is safe everywhere.
const maxSockPath = 103

// shortDir returns the private directory used when the usual one makes
// the socket path too long: /tmp/runtime-<uid>, the same directory
// dirs.TempRuntimeDir gives when TMPDIR is unset. A variable for tests.
var shortDir = func() string {
	return "/tmp/runtime-" + strconv.Itoa(os.Getuid())
}

// Lock makes this process the instance for id, or returns ErrRunning.
// id is usually the app ID ("org.example.App"); o may be nil.
//
// Inside a sys/elevate helper process Lock (and so Start) returns an
// error: the helper runs with administrator rights and must not create
// files in the user's folders (new in 0.3).
func Lock(id string, o *Options) (*Instance, error) {
	if err := privilege.RefuseHelper("instance"); err != nil {
		return nil, err
	}
	lockPath, sock, err := paths(id, o)
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(lockPath, os.O_RDWR|os.O_CREATE|lockFlags, 0o600)
	if err != nil {
		return nil, err
	}
	if err := tryLock(f); err != nil {
		f.Close()
		if errors.Is(err, errLocked) {
			return nil, ErrRunning
		}
		return nil, err
	}
	// We hold the lock, so any socket file left is stale.
	os.Remove(sock)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		f.Close()
		return nil, err
	}
	os.Chmod(sock, 0o600)
	f.Truncate(0)
	fmt.Fprintf(f, "%d\n", os.Getpid())
	inst := &Instance{lock: f, ln: ln, sock: sock, messages: make(chan *Message), done: make(chan struct{})}
	inst.wg.Add(1)
	go inst.accept()
	return inst, nil
}

// Messages delivers what later launches send. It is closed by
// StopListening and by Close. Read it promptly: senders wait (up to
// their timeout) until a message is taken.
func (in *Instance) Messages() <-chan *Message { return in.messages }

func (in *Instance) accept() {
	defer in.wg.Done()
	var conns sync.WaitGroup
	defer func() {
		conns.Wait()
		close(in.messages)
	}()
	var delay time.Duration
	for {
		c, err := in.ln.Accept()
		if err != nil {
			// Only Close and StopListening end this: the lock is held
			// until Close, so nobody else can take the messages.
			// Anything else, such as running out of file descriptors,
			// may pass.
			delay = min(max(2*delay, 5*time.Millisecond), time.Second)
			select {
			case <-in.done:
				return
			case <-time.After(delay):
			}
			continue
		}
		delay = 0
		conns.Add(1)
		go func() {
			defer conns.Done()
			in.serve(c)
		}()
	}
}

// maxFrame bounds one message.
const maxFrame = 16 << 20

// connTimeout is how long reading a connection's message may take, and
// writeTimeout how long sending the reply may.
// connTimeout is a variable for tests.
var connTimeout = 30 * time.Second

const writeTimeout = 10 * time.Second

// replyTimeout is how long a message may stay unanswered before it gets
// an empty reply. A variable for tests.
var replyTimeout = 25 * time.Second

func (in *Instance) serve(c net.Conn) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(connTimeout))
	// Close and StopListening must not wait for a peer that is silent.
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		select {
		case <-in.done:
			c.SetReadDeadline(time.Now())
		case <-stop:
		}
	}()
	r := bufio.NewReader(c)
	b, err := readFrame(r)
	if err != nil {
		return
	}
	m, err := decodeMessage(b)
	if err != nil {
		return
	}
	reply := make(chan []byte, 1)
	m.reply, m.once = reply, new(sync.Once)
	// Not delivered once the instance stops, also when a reader is ready.
	select {
	case <-in.done:
		return
	default:
	}
	select {
	case in.messages <- m:
	case <-in.done:
		return
	}
	// Looked at only now: a RequireReply made before the message was
	// received is seen. Without it, silence ends in an empty reply.
	must := in.mustReply.Load()
	var late <-chan time.Time
	if !must {
		late = time.After(replyTimeout)
	}
	var data []byte
	select {
	case data = <-reply:
	case <-in.done:
		// A reply made just before is ready too, and select picks at
		// random: send it.
		select {
		case data = <-reply:
		default:
			if in.quiet || must {
				return // closed without an answer: the sender tries again
			}
		}
	case <-late:
	}
	// The time for reading may be up when the message was taken late; a
	// connection closed without the reply would look like quitting.
	c.SetWriteDeadline(time.Now().Add(writeTimeout))
	writeFrame(c, data)
}

func readFrame(r io.Reader) ([]byte, error) {
	var n [4]byte
	if _, err := io.ReadFull(r, n[:]); err != nil {
		return nil, err
	}
	size := binary.BigEndian.Uint32(n[:])
	if size > maxFrame {
		return nil, errors.New("instance: message too big")
	}
	// Not make([]byte, size): a peer that announces 16 MiB and sends
	// nothing would cost that much memory for every connection.
	b, err := io.ReadAll(io.LimitReader(r, int64(size)))
	if err == nil && uint32(len(b)) != size {
		err = io.ErrUnexpectedEOF
	}
	return b, err
}

func writeFrame(w io.Writer, b []byte) error {
	buf := binary.BigEndian.AppendUint32(make([]byte, 0, 4+len(b)), uint32(len(b)))
	_, err := w.Write(append(buf, b...))
	return err
}

// RequireReply says that this program calls Reply for every message it
// has acted on, so that no answer is ever made up for it. A message
// without a Reply then gets none: not after 25 seconds and not when
// Close is called. Its sender waits until its own time is up, and its
// error does not match ErrRunning; when the instance ends or closes
// while it still waits, it gets an error matching ErrNotRunning, and
// Start takes over. So a program that hangs with a later launch's file
// in hand no longer passes for one that opened it. Call it before the
// first receive from Messages. The connection of a message that is never
// answered stays open until Close or StopListening.
//
// Experimental: new in 0.5.
func (in *Instance) RequireReply() { in.mustReply.Store(true) }

// StopListening stops taking messages and keeps the lock until Close,
// for a program that is ending and still has to save. It closes the
// listener and the connections, and Messages is closed. A delivered
// message that has no Reply yet gets no answer: its sender's Call returns
// an error matching ErrNotRunning, and Start tries again until it can
// take the lock. A Reply made before is still sent; after StopListening,
// Reply does nothing. It returns when all connections are done. It may be
// called more than once, and Close may be called with or without it.
//
// Experimental: new in 0.4.
func (in *Instance) StopListening() { in.stop(true) }

// stop ends the listener and the connections. The first call decides
// what messages without a reply get; later ones wait for it.
func (in *Instance) stop(quiet bool) {
	in.stopping.Do(func() {
		in.quiet = quiet
		close(in.done)
		in.ln.Close()
		in.wg.Wait()
		os.Remove(in.sock)
	})
}

// Close stops listening and releases the lock. It interrupts connections
// that are still waiting to read a message, so a peer whose message Close
// cuts off is dropped: its Call fails, and the program never sees the
// message. Messages already delivered keep their reply path, and
// unanswered ones get an empty reply, so a program may act on a message
// and close without a Reply. After StopListening, they have had no answer
// and Close only releases the lock. With RequireReply, unanswered
// messages get no answer here either.
func (in *Instance) Close() error {
	in.stop(false)
	in.closing.Do(func() { in.lock.Close() })
	return nil
}

// NewMessage returns a Message holding args, the working directory and
// the activation token from the environment.
func NewMessage(args []string) Message {
	m := Message{Args: args}
	m.Dir, _ = os.Getwd()
	m.ActivationToken = os.Getenv("XDG_ACTIVATION_TOKEN")
	if m.ActivationToken == "" {
		m.ActivationToken = os.Getenv("DESKTOP_STARTUP_ID")
	}
	return m
}

// Call sends m to the running instance for id and returns its reply. o
// may be nil. Give ctx a deadline: an instance with RequireReply that
// hangs never answers.
//
// The error matches ErrNotRunning when the instance can't be reached, or
// closes the connection before any of its answer arrives: it is quitting
// or has ended, so it has not answered m. A reply that is cut off, and a
// ctx that is done once connected, do not match it.
//
// Inside a sys/elevate helper process Call (and so Send) returns an
// error: the socket lives in the user's folders (new in 0.3).
func Call(ctx context.Context, id string, o *Options, m Message) ([]byte, error) {
	if err := privilege.RefuseHelper("instance"); err != nil {
		return nil, err
	}
	lockPath, sock, err := paths(id, o)
	if err != nil {
		return nil, err
	}
	var d net.Dialer
	var c net.Conn
	// The instance may have just taken the lock and not be listening yet.
	for try := 0; ; try++ {
		c, err = d.DialContext(ctx, "unix", sock)
		if err == nil {
			break
		}
		if try == 20 || ctx.Err() != nil {
			return nil, ErrNotRunning // as it is: programs compare with ==
		}
		time.Sleep(25 * time.Millisecond)
	}
	defer c.Close()
	allowRaise(lockPath)
	if dl, ok := ctx.Deadline(); ok {
		c.SetDeadline(dl)
	}
	stop := context.AfterFunc(ctx, func() { c.SetDeadline(time.Now()) })
	defer stop()
	b, err := encodeMessage(m)
	if err != nil {
		return nil, err
	}
	// The instance would close the connection, which looks like quitting.
	if len(b) > maxFrame {
		return nil, errors.New("instance: message too big")
	}
	if err := writeFrame(c, b); err != nil {
		return nil, noAnswer(ctx, err)
	}
	r := bufio.NewReader(&closeReader{ctx, c})
	if _, err := r.Peek(1); err != nil {
		return nil, noAnswer(ctx, err)
	}
	reply, err := readFrame(r)
	if err != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return reply, err
}

// closeReader reads from c until ctx is done, in short waits. Windows
// sometimes never completes a read of a Unix socket that waits when the
// other end closes it (1 in 1,700 on GitHub's arm64 runners); the next
// read then gets the EOF. A wait that is cut short loses no data.
type closeReader struct {
	ctx context.Context
	c   net.Conn
}

func (r *closeReader) Read(p []byte) (int, error) {
	for {
		t := time.Now().Add(250 * time.Millisecond)
		if dl, ok := r.ctx.Deadline(); ok && dl.Before(t) {
			t = dl
		}
		r.c.SetReadDeadline(t)
		// After setting it, as Call sets one too when ctx ends.
		if err := r.ctx.Err(); err != nil {
			return 0, err
		}
		n, err := r.c.Read(p)
		if n > 0 || !errors.Is(err, os.ErrDeadlineExceeded) {
			return n, err
		}
	}
}

// noAnswer is Call's error for a connection that failed with err before
// any of the answer arrived.
func noAnswer(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, io.EOF) || connectionLost(err) {
		return fmt.Errorf("%w: it closed the connection without an answer: %w", ErrNotRunning, err)
	}
	return err
}

// Send is Call without the reply.
func Send(ctx context.Context, id string, o *Options, m Message) error {
	_, err := Call(ctx, id, o, m)
	return err
}

// startTimeout is how long Start tries to hand over its arguments. A
// variable for tests.
var startTimeout = 30 * time.Second

// Start takes the lock for id or, if another instance has it, sends it
// args (with NewMessage) and returns ErrRunning once it has answered,
// so the caller can exit.
//
// When the other instance ends, or stops listening (StopListening),
// before it has answered, Start waits for the lock, takes its place and
// returns the new Instance; or, when another launch got there first,
// sends that one the arguments. All of this takes at most 30 seconds.
// When the instance that holds the lock can't be reached or doesn't
// answer in that time, the error says why and does not match ErrRunning,
// since nobody may have the arguments (before 0.4 it did). An instance
// that has taken them counts as having answered when it then calls Close
// without a Reply, and also after 25 seconds without one (see Reply), so
// one that hangs just after taking them gives ErrRunning. One that has
// RequireReply counts only when it has called Reply.
func Start(id string, args []string) (*Instance, error) {
	ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()
	msg := NewMessage(args)
	var sendErr error
	for {
		inst, err := Lock(id, nil)
		if !errors.Is(err, ErrRunning) {
			return inst, err
		}
		if sendErr != nil && ctx.Err() != nil {
			break
		}
		sendErr = Send(ctx, id, nil, msg)
		if sendErr == nil {
			return nil, ErrRunning
		}
		// Without an answer the message has not been acted on, so it
		// is sent again. After any other error only the lock is tried
		// once more: the instance may have ended meanwhile.
		if !errors.Is(sendErr, ErrNotRunning) {
			if inst, err := Lock(id, nil); !errors.Is(err, ErrRunning) {
				return inst, err
			}
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(50 * time.Millisecond):
		}
	}
	return nil, fmt.Errorf("instance: another instance is running, but sending to it failed: %w", sendErr)
}
