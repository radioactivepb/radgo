package decode

// Frames that stay on the graphics card, see Options.KeepOnCard. A decoder has
// few textures and wants them back, so each picture is copied, on the card,
// into a texture that other devices and processes can open. A frame has it
// until its Release.

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
	"weak"

	"git.radon.win/radon/radgo/internal/vidframe"
	"git.radon.win/radon/radgo/radlib/internal/wincom"
	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radlib/video"
)

var (
	dxgiDLL           = win32.NewDLL("dxgi.dll")
	procCreateFactory = dxgiDLL.Proc("CreateDXGIFactory1")
	iidFactory1       = wincom.MustGUID("770aae78-f26f-4dba-a829-253c83d1b387")
	iidDXGIDevice     = wincom.MustGUID("54ec77fa-1377-44e6-8c32-88fd5f44c84c")
	iidDXGIResource1  = wincom.MustGUID("30961379-4609-4a41-998e-54fe567ee0c1")
)

const (
	factoryEnumAdapters1     = 12
	dxgiDeviceGetAdapter     = 7
	adapterGetDesc           = 8
	resourceCreateHandle     = 13
	bindShaderResource       = 0x8
	miscShared, miscNTHandle = 0x2, 0x800
	sharedRead               = 0x80000000

	mfKeepLimit = 5 * time.Second // for the copy of one picture

	// mfMostKept is how many frames may be on the card at once; more are in
	// ordinary memory. A decoder holds back up to 16 pictures, some of them
	// without need, and gives them out together when it is drained, beside
	// those that it is at work on and those that are on the screen.
	mfMostKept = 32
)

// mfPlainFrames is how many frames go to ordinary memory at once after one was
// loaded: who asks once will ask for the next ones too.
var mfPlainFrames = 30 // tests change it

// adapterDesc is DXGI_ADAPTER_DESC.
type adapterDesc struct {
	name                             [128]uint16
	vendor, device, subSys, revision uint32
	video, system, shared            uintptr
	luid                             [2]uint32
}

// mfAdapterID returns the vidframe.Shared.Card of an IDXGIAdapter: its LUID,
// which is the same in all processes.
func mfAdapterID(adapter uintptr) (id [32]byte, ok bool) {
	d := new(adapterDesc)
	if wincom.Call(adapter, adapterGetDesc, uintptr(unsafe.Pointer(d))) < 0 {
		return id, false
	}
	binary.LittleEndian.PutUint32(id[:], d.luid[0])
	binary.LittleEndian.PutUint32(id[4:], d.luid[1])
	return id, true
}

// mfAdapter returns the IDXGIAdapter1 with an ID, to be released.
func mfAdapter(id [32]byte) (uintptr, error) {
	if err := procCreateFactory.Find(); err != nil {
		return 0, err
	}
	out := new(uintptr)
	r, _, _ := procCreateFactory.Call(guidArg(&iidFactory1), uintptr(unsafe.Pointer(out)))
	if err := mfResult("CreateDXGIFactory1", r); err != nil {
		return 0, err
	}
	factory := *out
	defer wincom.Release(factory)
	for i := range uintptr(64) {
		*out = 0
		if wincom.Call(factory, factoryEnumAdapters1, i, uintptr(unsafe.Pointer(out))) < 0 {
			break
		}
		if x, ok := mfAdapterID(*out); ok && x == id {
			return *out, nil
		}
		wincom.Release(*out)
	}
	return 0, errors.New("the graphics card that draws the windows is gone")
}

// identify finds c.id.
func (c *mfCard) identify() {
	dev, err := wincom.QueryInterface(c.dev, &iidDXGIDevice)
	if err != nil {
		return
	}
	defer wincom.Release(dev)
	out := new(uintptr)
	if wincom.Call(dev, dxgiDeviceGetAdapter, uintptr(unsafe.Pointer(out))) >= 0 {
		c.id, _ = mfAdapterID(*out)
		wincom.Release(*out)
	}
}

// mfOnCard is a texture that other devices can open.
type mfOnCard struct {
	tex, query uintptr // the query says when the card has done the copy
	desc       textureDesc
	shared     vidframe.Shared
}

var mfKeptIDs atomic.Uint64

func newKept(c *mfCard, desc *textureDesc) (k *mfOnCard, err error) {
	k = &mfOnCard{desc: *desc}
	defer func() {
		if err != nil {
			k.release()
			k = nil
		}
	}()
	want := &textureDesc{width: desc.width, height: desc.height, mips: 1, array: 1, format: desc.format, samples: 1,
		bind: bindShaderResource, misc: miscShared | miscNTHandle}
	out := new(uintptr)
	if err := mfCheck("CreateTexture2D", wincom.Call(c.dev, slotDeviceCreateTexture2D, uintptr(unsafe.Pointer(want)), 0,
		uintptr(unsafe.Pointer(out)))); err != nil {
		return k, err
	}
	k.tex = *out
	*out = 0
	event := new([2]uint32) // D3D11_QUERY_DESC of D3D11_QUERY_EVENT
	if err := mfCheck("CreateQuery", wincom.Call(c.dev, slotDeviceCreateQuery, uintptr(unsafe.Pointer(event)), uintptr(unsafe.Pointer(out)))); err != nil {
		return k, err
	}
	k.query = *out
	r, err := wincom.QueryInterface(k.tex, &iidDXGIResource1)
	if err != nil {
		return k, err
	}
	defer wincom.Release(r)
	*out = 0
	if err := mfCheck("CreateSharedHandle", wincom.Call(r, resourceCreateHandle, 0, sharedRead, 0, uintptr(unsafe.Pointer(out)))); err != nil {
		return k, err
	}
	size := image.Pt(int(desc.width), int(desc.height))
	k.shared = vidframe.Shared{Handle: *out, Card: c.id, ID: mfKeptIDs.Add(1), Sizes: [2]image.Point{size, size.Div(2)}}
	return k, nil
}

// release lets go of the texture. It lasts for as long as others have it open.
func (k *mfOnCard) release() {
	if k.shared.Handle != 0 {
		win32.CloseHandle(win32.Handle(k.shared.Handle))
	}
	wincom.Release(k.query)
	wincom.Release(k.tex)
	k.tex, k.query, k.shared.Handle = 0, 0, 0
}

// done reports whether the card has filled the texture. With wait it waits for
// that.
func (k *mfOnCard) done(c *mfCard, wait bool) (bool, error) {
	v := new(uint32)
	for begin := time.Now(); ; time.Sleep(200 * time.Microsecond) {
		hr := wincom.Call(c.ctx, slotContextGetData, k.query, uintptr(unsafe.Pointer(v)), unsafe.Sizeof(*v), 0)
		if err := mfCheck("GetData", hr); err != nil {
			return false, err
		}
		if hr == 0 && *v != 0 { // else S_FALSE
			return true, nil
		}
		if !wait {
			return false, nil
		}
		if time.Since(begin) > mfKeepLimit {
			return false, &mfError{"the graphics card does not answer", dxgiDeviceHung}
		}
	}
}

// keep returns a texture for the next picture, or nil if that goes to ordinary
// memory.
func (s *mfSession) keep(desc *textureDesc) *mfOnCard {
	if !s.opts.KeepOnCard {
		return nil
	}
	if s.refused != nil {
		notKept("the card refused an earlier one: %v", s.refused)
		return nil
	}
	if s.plain > 0 {
		s.plain--
		notKept("the samples of an earlier one were asked for")
		return nil
	}
	if n := s.lent(); n >= mfMostKept {
		notKept("%d frames are in use", n)
		return nil
	}
	for len(s.kept) > 0 {
		k := s.kept[len(s.kept)-1]
		s.kept = s.kept[:len(s.kept)-1]
		if k.desc.width == desc.width && k.desc.height == desc.height && k.desc.format == desc.format {
			return k
		}
		k.release()
	}
	k, err := newKept(s.card, desc)
	if err != nil { // it won't do the next time either
		s.refused = err
		notKept("the card refused it: %v", err)
		return nil
	}
	return k
}

// notKept tells a test why a picture goes to ordinary memory.
func notKept(format string, a ...any) {
	if f := vidframe.NotKept.Load(); f != nil {
		(*f)(fmt.Sprintf(format, a...))
	}
}

// keepFree takes textures back that no frame has.
func (s *mfSession) keepFree(ks []*mfOnCard) {
	for _, k := range ks {
		if len(s.kept) < mfSpareSamples && s.mft != 0 {
			s.kept = append(s.kept, k)
		} else {
			k.release()
		}
	}
}

func (s *mfSession) keepNone() {
	for _, k := range s.kept {
		k.release()
	}
	s.kept = nil
}

// mfLent has the frames that are on the card.
var mfLent sync.Map // weak.Pointer[video.Frame] -> vidframe.Shared

func init() {
	vidframe.SharedOf = func(f any) (vidframe.Shared, bool) {
		v, ok := mfLent.Load(weak.Make(f.(*video.Frame)))
		if !ok {
			return vidframe.Shared{}, false
		}
		return v.(vidframe.Shared), true
	}
}

// mfLoan is a frame's texture.
type mfLoan struct {
	s     *mfSession
	k     *mfOnCard
	key   weak.Pointer[video.Frame]
	given atomic.Bool
}

func (l *mfLoan) give() {
	if !l.given.Swap(true) {
		mfLent.Delete(l.key)
		l.s.returned(func() { l.s.keptBack = append(l.s.keptBack, l.k) })
	}
}

// lend makes f a frame that is in k. Its samples come when somebody asks for
// them, also after the decoder was closed: the card stays until the last frame
// is released.
func (s *mfSession) lend(f *video.Frame, k *mfOnCard, l mfLayout) {
	s.mu.Lock()
	s.loans++
	s.mu.Unlock()
	loan := &mfLoan{s: s, k: k, key: weak.Make(f)}
	shared := k.shared
	shared.At = image.Pt(l.x, l.y)
	mfLent.Store(loan.key, shared)
	var mem []byte
	f.OnLoad = func(f *video.Frame) error {
		return s.run(func() error {
			s.plain = mfPlainFrames
			err := s.loader.copy(s.card, k.tex, 0, &k.desc, nil, l, mfPacket{})
			if err != nil {
				return err
			}
			_, err = s.loader.read(s.card, true, func(_ mfLayout, _ mfPacket, planes *mfPlanes, _ *mfOnCard) {
				mem = s.pool.get(planes.size())
				planes.copyTo(f, mem)
			})
			return err
		})
	}
	f.OnRelease = func(*video.Frame) {
		if mem != nil && !loan.given.Load() {
			s.pool.put(mem)
		}
		loan.give()
	}
	runtime.AddCleanup(f, (*mfLoan).give, loan)
}
