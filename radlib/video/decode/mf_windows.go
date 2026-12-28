package decode

// The parts of Media Foundation that are used here, from the Windows SDK's
// mfapi.h, mftransform.h, mfobjects.h and mferror.h and their documentation.

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/internal/wincom"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

var (
	mfplat = win32.NewDLL("mfplat.dll")
	mfole  = win32.NewDLL("ole32.dll")

	procMFStartup             = mfplat.Proc("MFStartup")
	procMFShutdown            = mfplat.Proc("MFShutdown")
	procMFTEnumEx             = mfplat.Proc("MFTEnumEx")
	procMFCreateMediaType     = mfplat.Proc("MFCreateMediaType")
	procMFCreateSample        = mfplat.Proc("MFCreateSample")
	procMFCreateMemoryBuffer  = mfplat.Proc("MFCreateMemoryBuffer")
	procMFCreateAlignedBuffer = mfplat.Proc("MFCreateAlignedMemoryBuffer")
	procMFCreateDXGIManager   = mfplat.Proc("MFCreateDXGIDeviceManager")
	procCoTaskMemFree         = mfole.Proc("CoTaskMemFree")
)

const (
	mfVersion         = 0x00020070 // MF_VERSION
	mfStartupNoSocket = 0x1        // MFSTARTUP_LITE: no network

	mftEnumSync     = 0x01
	mftEnumAsync    = 0x02
	mftEnumHardware = 0x04
	mftEnumSort     = 0x40 // MFT_ENUM_FLAG_SORTANDFILTER

	mftCommandFlush         = 0x0
	mftCommandDrain         = 0x1
	mftSetD3DManager        = 0x2
	mftNotifyBeginStreaming = 0x10000000
	mftNotifyEndOfStream    = 0x10000002
	mftNotifyStartOfStream  = 0x10000003

	mftOutputProvidesSamples = 0x100
	mftOutputNoSample        = 0x300

	eventNoWait           = 0x1
	meTransformNeedInput  = 601
	meTransformHaveOutput = 602
	meTransformDrainDone  = 603
	lock2DRead            = 0x1
	mfInterlaceMixed      = 7
)

// HRESULTs.
const (
	eNotImpl            = 0x80004001
	mfeInvalidMediaType = 0xC00D36B4
	mfeNotAccepting     = 0xC00D36B5
	mfeNoMoreTypes      = 0xC00D36B9
	mfeNoEvents         = 0xC00D3E80
	mfeShutdown         = 0xC00D3E85
	mfeTypeNotSet       = 0xC00D6D60
	mfeStreamChange     = 0xC00D6D61
	mfeNeedMoreInput    = 0xC00D6D72

	dxgiDeviceRemoved  = 0x887A0005
	dxgiDeviceHung     = 0x887A0006
	dxgiDeviceReset    = 0x887A0007
	dxgiStillDrawing   = 0x887A000A
	dxgiDriverInternal = 0x887A0020
)

// Slots of the interfaces' methods.
const (
	// IMFAttributes, and so IMFMediaType, IMFSample, IMFActivate and
	// IMFMediaEvent.
	attrGetUINT32          = 7
	attrGetUINT64          = 8
	attrGetGUID            = 10
	attrGetAllocatedString = 13
	attrGetBlob            = 15
	attrSetUINT32          = 21
	attrSetUINT64          = 22
	attrSetGUID            = 24

	activateObject   = 33
	activateShutdown = 34

	sampleGetTime          = 35
	sampleSetTime          = 36
	sampleSetDuration      = 38
	sampleGetBufferCount   = 39
	sampleGetBufferByIndex = 40
	sampleToContiguous     = 41
	sampleAddBuffer        = 42

	eventGetType = 33

	bufferLock             = 3
	bufferUnlock           = 4
	bufferGetCurrentLength = 5
	bufferSetCurrentLength = 6

	buffer2DLock     = 3
	buffer2DUnlock   = 4
	buffer2DLockSize = 10

	dxgiBufferGetResource    = 3
	dxgiBufferGetSubresource = 4

	managerResetDevice = 7

	mftGetStreamIDs            = 5
	mftGetOutputStreamInfo     = 7
	mftGetAttributes           = 8
	mftGetOutputAvailableType  = 14
	mftSetInputType            = 15
	mftSetOutputType           = 16
	mftGetOutputCurrentType    = 18
	mftProcessMessage          = 23
	mftProcessInput            = 24
	mftProcessOutput           = 25
	eventGeneratorGetEvent     = 3
	slotDeviceRemovedReason    = 39
	slotDeviceCreateTexture2D  = 5
	slotContextMap             = 14
	slotContextUnmap           = 15
	slotContextCopySubresource = 46
	slotContextFlush           = 111
)

var (
	mtMajorType   = wincom.MustGUID("48eba18e-f8c9-4687-bf11-0a74c9f96a8f")
	mtSubtype     = wincom.MustGUID("f7e34c9a-42e8-4714-b74b-cb29d72c35e5")
	mtFrameSize   = wincom.MustGUID("1652c33d-d6b2-4012-b834-72030849a37d")
	mtPixelAspect = wincom.MustGUID("c6376a1e-8d0a-4027-be45-6d9a0ad39bb6")
	mtInterlace   = wincom.MustGUID("e2724bb8-e676-4806-b4b2-a8d6efb44ccd")
	mtStride      = wincom.MustGUID("644b4e48-1e02-4516-b0eb-c01ca9d49ac6")
	mtAperture    = wincom.MustGUID("d7388766-18fe-48c6-a177-ee894867c8c4")
	mtGeometric   = wincom.MustGUID("66758743-7e5f-400d-980a-aa8596c85696")
	mtNominal     = wincom.MustGUID("c21b8ee5-b956-4071-8daf-325edf5cab11")
	mtPrimaries   = wincom.MustGUID("dbfbe4d7-0740-4ee0-8192-850ab0e21935")
	mtTransfer    = wincom.MustGUID("5fb0fce9-be5c-4935-a811-ec838f8eed93")
	mtMatrix      = wincom.MustGUID("3e23d450-2c75-4d25-a00e-b91670d12327")
	mtSiting      = wincom.MustGUID("65df2370-c773-4c33-aa64-843e068efb0c")

	saD3D11Aware       = wincom.MustGUID("206b4fc8-fcf9-4c51-afe3-9764369e33a0")
	transformAsync     = wincom.MustGUID("f81a699a-649a-497d-8c73-29f8fed6ad7a")
	transformUnlock    = wincom.MustGUID("e5666d6b-3422-4eb6-a421-da7db1f8e207")
	mftFriendlyName    = wincom.MustGUID("314ffbae-5b41-4c95-9c19-4e7d586face3")
	sampleCleanPoint   = wincom.MustGUID("9cdf01d8-a0f0-43ba-b077-eaa06cbd728a")
	sampleDiscontinued = wincom.MustGUID("9cdf01d9-a0f0-43ba-b077-eaa06cbd728a")

	mediaTypeVideo       = wincom.MustGUID("73646976-0000-0010-8000-00aa00389b71")
	categoryVideoDecoder = wincom.MustGUID("d6c02d4b-6833-45b4-971a-05a4b04bab91")

	iidTransform      = wincom.MustGUID("bf94c121-5b05-4e6f-8000-ba598961414d")
	iidEventGenerator = wincom.MustGUID("2cd0bd52-bcd5-4b89-b62c-eadc0c031e7d")
	iid2DBuffer       = wincom.MustGUID("7dc9d5f9-9ed9-44ec-9bbf-0600bb589fbb")
	iid2DBuffer2      = wincom.MustGUID("33ae5ea6-4316-436f-8ddd-d73d22f829ec")
	iidDXGIBuffer     = wincom.MustGUID("e7174cfa-1c9e-48b1-8866-626226bfc258")
	iidTexture2D      = wincom.MustGUID("6f15aaf2-d208-4e89-9ab4-489535d34f9c")

	subH264   = fourCCGUID("H264")
	subHEVC   = fourCCGUID("HEVC")
	subHEVCES = fourCCGUID("HEVS")
	subVP9    = fourCCGUID("VP90")
	subAV1    = fourCCGUID("AV01")
	subNV12   = fourCCGUID("NV12")
	subP010   = fourCCGUID("P010")
)

// fourCCGUID is the GUID of a video format with a four character code.
func fourCCGUID(s string) wincom.GUID {
	g := mediaTypeVideo
	g.Data1 = uint32(s[0]) | uint32(s[1])<<8 | uint32(s[2])<<16 | uint32(s[3])<<24
	return g
}

// mftRegisterType is MFT_REGISTER_TYPE_INFO.
type mftRegisterType struct{ major, subtype wincom.GUID }

// mftOutputStreamInfo is MFT_OUTPUT_STREAM_INFO.
type mftOutputStreamInfo struct{ flags, size, alignment uint32 }

// mftOutputBuffer is MFT_OUTPUT_DATA_BUFFER.
type mftOutputBuffer struct {
	stream uint32
	sample uintptr
	status uint32
	events uintptr
}

// mfVideoArea is MFVideoArea: two MFOffsets, each a fraction and a whole
// number, and a SIZE.
type mfVideoArea struct {
	xFraction uint16
	x         int16
	yFraction uint16
	y         int16
	w, h      int32
}

// mfError is a call that failed.
type mfError struct {
	what string
	hr   uint32
}

func (e *mfError) Error() string { return fmt.Sprintf("%s: %v", e.what, win32.HRESULT(int32(e.hr))) }

// mfCheck returns the error of hr, or nil.
func mfCheck(what string, hr win32.HRESULT) error {
	if hr < 0 {
		return &mfError{what, uint32(hr)}
	}
	return nil
}

func mfResult(what string, r uintptr) error { return mfCheck(what, win32.HRESULT(int32(uint32(r)))) }

// mfWords returns a 64-bit argument as the machine passes it: one word, or
// two on a 32-bit one.
func mfWords(v uint64) []uintptr {
	if unsafe.Sizeof(uintptr(0)) == 8 {
		return []uintptr{uintptr(v)}
	}
	return []uintptr{uintptr(uint32(v)), uintptr(uint32(v >> 32))}
}

// The attribute keys and IIDs that are passed are package variables, which
// don't move, so their addresses can be kept in a uintptr.
func guidArg(g *wincom.GUID) uintptr { return uintptr(unsafe.Pointer(g)) }

func setUint32(obj uintptr, key *wincom.GUID, v uint32) error {
	return mfCheck("SetUINT32", wincom.Call(obj, attrSetUINT32, guidArg(key), uintptr(v)))
}

func setUint64(obj uintptr, key *wincom.GUID, v uint64) error {
	return mfCheck("SetUINT64", wincom.Call(obj, attrSetUINT64, append([]uintptr{guidArg(key)}, mfWords(v)...)...))
}

func setGUID(obj uintptr, key, v *wincom.GUID) error {
	return mfCheck("SetGUID", wincom.Call(obj, attrSetGUID, guidArg(key), guidArg(v)))
}

func getUint32(obj uintptr, key *wincom.GUID) (uint32, bool) {
	v := new(uint32)
	hr := wincom.Call(obj, attrGetUINT32, guidArg(key), uintptr(unsafe.Pointer(v)))
	return *v, hr >= 0
}

func getUint64(obj uintptr, key *wincom.GUID) (uint64, bool) {
	v := new(uint64)
	hr := wincom.Call(obj, attrGetUINT64, guidArg(key), uintptr(unsafe.Pointer(v)))
	return *v, hr >= 0
}

func getGUID(obj uintptr, key *wincom.GUID) (wincom.GUID, bool) {
	v := new(wincom.GUID)
	hr := wincom.Call(obj, attrGetGUID, guidArg(key), uintptr(unsafe.Pointer(v)))
	return *v, hr >= 0
}

// getArea reads an MFVideoArea stored as a blob.
func getArea(obj uintptr, key *wincom.GUID) (mfVideoArea, bool) {
	v := new(mfVideoArea)
	n := new(uint32)
	hr := wincom.Call(obj, attrGetBlob, guidArg(key), uintptr(unsafe.Pointer(v)), unsafe.Sizeof(*v), uintptr(unsafe.Pointer(n)))
	return *v, hr >= 0 && uintptr(*n) == unsafe.Sizeof(*v)
}

func getString(obj uintptr, key *wincom.GUID) string {
	p := new(uintptr)
	n := new(uint32)
	hr := wincom.Call(obj, attrGetAllocatedString, guidArg(key), uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(n)))
	if hr < 0 || *p == 0 {
		return ""
	}
	defer procCoTaskMemFree.Call(*p)
	return syscall.UTF16ToString(unsafe.Slice(win32.FromLParam[uint16](*p), min(*n, 512)))
}

func newMediaType() (uintptr, error) {
	p := new(uintptr)
	r, _, err := procMFCreateMediaType.Call(uintptr(unsafe.Pointer(p)))
	if *p == 0 && r == 0 {
		return 0, fmt.Errorf("MFCreateMediaType: %w", err)
	}
	return *p, mfResult("MFCreateMediaType", r)
}

// newSample makes a sample with one buffer of size bytes, aligned to
// alignment bytes (a power of two, or 0).
func newSample(size, alignment uint32) (sample, buffer uintptr, err error) {
	p := new([2]uintptr)
	var r uintptr
	if alignment > 1 {
		r, _, _ = procMFCreateAlignedBuffer.Call(uintptr(size), uintptr(alignment-1), uintptr(unsafe.Pointer(&p[0])))
	} else {
		r, _, _ = procMFCreateMemoryBuffer.Call(uintptr(size), uintptr(unsafe.Pointer(&p[0])))
	}
	if err := mfResult("MFCreateMemoryBuffer", r); err != nil || p[0] == 0 {
		return 0, 0, fmt.Errorf("MFCreateMemoryBuffer of %d bytes: %w", size, err)
	}
	r, _, _ = procMFCreateSample.Call(uintptr(unsafe.Pointer(&p[1])))
	if err := mfResult("MFCreateSample", r); err != nil || p[1] == 0 {
		wincom.Release(p[0])
		return 0, 0, fmt.Errorf("MFCreateSample: %w", err)
	}
	if err := mfCheck("AddBuffer", wincom.Call(p[1], sampleAddBuffer, p[0])); err != nil {
		wincom.Release(p[0])
		wincom.Release(p[1])
		return 0, 0, err
	}
	return p[1], p[0], nil
}

// mfEnum returns the IMFActivates of the video decoders for a subtype, the
// best first. Release each.
func mfEnum(flags uint32, subtype *wincom.GUID) ([]uintptr, error) {
	input := &mftRegisterType{mediaTypeVideo, *subtype}
	list := new(uintptr)
	count := new(uint32)
	// The category is a GUID passed by value, which each processor does in
	// its own way.
	var r uintptr
	switch runtime.GOARCH {
	case "arm64": // in two registers
		w := (*[2]uint64)(unsafe.Pointer(&categoryVideoDecoder))
		r, _, _ = procMFTEnumEx.Call(uintptr(w[0]), uintptr(w[1]), uintptr(flags),
			uintptr(unsafe.Pointer(input)), 0, uintptr(unsafe.Pointer(list)), uintptr(unsafe.Pointer(count)))
	case "386", "arm": // as four words on the stack
		w := (*[4]uint32)(unsafe.Pointer(&categoryVideoDecoder))
		r, _, _ = procMFTEnumEx.Call(uintptr(w[0]), uintptr(w[1]), uintptr(w[2]), uintptr(w[3]), uintptr(flags),
			uintptr(unsafe.Pointer(input)), 0, uintptr(unsafe.Pointer(list)), uintptr(unsafe.Pointer(count)))
	default: // amd64: as a pointer to it
		r, _, _ = procMFTEnumEx.Call(uintptr(unsafe.Pointer(&categoryVideoDecoder)), uintptr(flags),
			uintptr(unsafe.Pointer(input)), 0, uintptr(unsafe.Pointer(list)), uintptr(unsafe.Pointer(count)))
	}
	if err := mfResult("MFTEnumEx", r); err != nil {
		return nil, err
	}
	if *list == 0 {
		return nil, nil
	}
	defer procCoTaskMemFree.Call(*list)
	all := unsafe.Slice(win32.FromLParam[uintptr](*list), *count)
	for _, a := range all[min(len(all), mfMostActivates):] {
		wincom.Release(a)
	}
	return append([]uintptr(nil), all[:min(len(all), mfMostActivates)]...), nil
}
