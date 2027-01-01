package decode

import (
	"fmt"
	"sync"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radlib/sys/objc"
)

// The C functions and constants of CoreFoundation, CoreMedia, CoreVideo and
// VideoToolbox that system_darwin.go uses.

const (
	codecH264Type = 'a'<<24 | 'v'<<16 | 'c'<<8 | '1' // kCMVideoCodecType_H264
	codecHEVCType = 'h'<<24 | 'v'<<16 | 'c'<<8 | '1'
	codecVP9Type  = 'v'<<24 | 'p'<<16 | '0'<<8 | '9'
	codecAV1Type  = 'a'<<24 | 'v'<<16 | '0'<<8 | '1'

	pixel420v = '4'<<24 | '2'<<16 | '0'<<8 | 'v' // NV12, video range
	pixel420f = '4'<<24 | '2'<<16 | '0'<<8 | 'f' // NV12, full range
	pixelx420 = 'x'<<24 | '4'<<16 | '2'<<8 | '0' // P010, video range
	pixelxf20 = 'x'<<24 | 'f'<<16 | '2'<<8 | '0' // P010, full range

	decodeAsync    = 1 << 0 // kVTDecodeFrame_EnableAsynchronousDecompression
	decodeNoOutput = 1 << 1 // kVTDecodeFrame_DoNotOutputFrame

	blockAssureMemory = 1 << 0 // kCMBlockBufferAssureMemoryNowFlag
	lockReadOnly      = 1 << 0 // kCVPixelBufferLock_ReadOnly
	numberSInt32      = 3      // kCFNumberSInt32Type
	timeValid         = 1 << 0 // kCMTimeFlags_Valid

	errInvalidSession = -12903 // kVTInvalidSessionErr
	errMalfunction    = -12911 // kVTVideoDecoderMalfunctionErr
	// Apple doesn't document this one. After it a session fails every
	// picture, key frames too, two seconds each; a new one decodes.
	errStalled = -19092
)

// cmTime is a CMTime, timingInfo a CMSampleTimingInfo.
type cmTime struct {
	value     int64
	timescale int32
	flags     uint32
	epoch     int64
}

type timingInfo struct{ duration, presentation, decode cmTime }

// callbackRecord is a VTDecompressionOutputCallbackRecord.
type callbackRecord struct{ callback, refcon uintptr }

// osStatus is an error of these frameworks.
type osStatus int32

func (s osStatus) Error() string {
	name := map[osStatus]string{
		errInvalidSession: " (invalid session)", errMalfunction: " (decoder malfunction)",
		errStalled: " (the session stalled)",
		-12906:     " (no decoder)", -12909: " (bad data)", -12910: " (unsupported data format)",
		-12913: " (decoder not available now)", -17694: " (missing reference frame)",
	}[s]
	return fmt.Sprintf("OSStatus %d%s", int32(s), name)
}

var vt struct {
	once sync.Once
	err  error

	// CoreFoundation
	retain, release, dataCreate, numberCreate, numberValue, dictCreate, dictGet, equal, booleanValue uintptr
	keyCallBacks, valueCallBacks, trueValue, falseValue                                              uintptr

	// CoreMedia
	formatH264, formatHEVC, formatCreate, formatExtension, blockCreate, blockReplace, sampleCreate uintptr
	atomsKey, fullRangeKey                                                                         uintptr

	// CoreVideo
	lock, unlock, baseAddress, bytesPerRow, planeWidth, planeHeight, pixelType, planeCount uintptr
	ioSurface, surfaceID, cleanRect, attachment, primariesCode, transferCode, matrixCode   uintptr
	pixelTypeKey, ioSurfaceKey, metalKey, primariesKey, transferKey, matrixKey             uintptr
	chromaKey, chromaLeft, chromaCenter, chromaTopLeft, aspectKey, aspectH, aspectV        uintptr

	// VideoToolbox
	sessionCreate, sessionDecode, sessionWait, sessionFinish, sessionInvalidate, sessionAccepts uintptr
	sessionCopy, hardwareSupported, registerSupplemental                                        uintptr
	enableHardwareKey, requireHardwareKey, usingHardwareKey                                     uintptr

	output *ffi.Callback // of every session
}

func loadToolbox() error {
	vt.once.Do(func() { vt.err = load() })
	return vt.err
}

func load() error {
	if err := objc.Load(); err != nil {
		return err
	}
	var err error
	open := func(name string, funcs, globals, addresses map[string]*uintptr) {
		if err != nil {
			return
		}
		lib, e := ffi.Open("/System/Library/Frameworks/"+name+".framework/"+name, ffi.RTLD_LAZY)
		find := func(s string, p *uintptr, deref bool) {
			if e != nil {
				return
			}
			var v uintptr
			if v, e = lib.Sym(s); e == nil {
				if deref {
					v = ffi.Deref(v)
				}
				*p = v
			}
		}
		for s, p := range funcs {
			find(s, p, false)
		}
		for s, p := range globals {
			find(s, p, true)
		}
		for s, p := range addresses {
			find(s, p, false)
		}
		if e != nil {
			err = fmt.Errorf("decode: loading %s: %w", name, e)
		}
	}
	open("CoreFoundation", map[string]*uintptr{
		"CFRetain": &vt.retain, "CFRelease": &vt.release, "CFDataCreate": &vt.dataCreate,
		"CFNumberCreate": &vt.numberCreate, "CFNumberGetValue": &vt.numberValue,
		"CFDictionaryCreate": &vt.dictCreate, "CFDictionaryGetValue": &vt.dictGet,
		"CFEqual": &vt.equal, "CFBooleanGetValue": &vt.booleanValue,
	}, map[string]*uintptr{
		"kCFBooleanTrue": &vt.trueValue, "kCFBooleanFalse": &vt.falseValue,
	}, map[string]*uintptr{
		"kCFTypeDictionaryKeyCallBacks": &vt.keyCallBacks, "kCFTypeDictionaryValueCallBacks": &vt.valueCallBacks,
	})
	open("CoreMedia", map[string]*uintptr{
		"CMVideoFormatDescriptionCreateFromH264ParameterSets": &vt.formatH264,
		"CMVideoFormatDescriptionCreateFromHEVCParameterSets": &vt.formatHEVC,
		"CMVideoFormatDescriptionCreate":                      &vt.formatCreate,
		"CMFormatDescriptionGetExtension":                     &vt.formatExtension,
		"CMBlockBufferCreateWithMemoryBlock":                  &vt.blockCreate,
		"CMBlockBufferReplaceDataBytes":                       &vt.blockReplace,
		"CMSampleBufferCreateReady":                           &vt.sampleCreate,
	}, map[string]*uintptr{
		"kCMFormatDescriptionExtension_SampleDescriptionExtensionAtoms": &vt.atomsKey,
		"kCMFormatDescriptionExtension_FullRangeVideo":                  &vt.fullRangeKey,
	}, nil)
	open("CoreVideo", map[string]*uintptr{
		"CVPixelBufferLockBaseAddress": &vt.lock, "CVPixelBufferUnlockBaseAddress": &vt.unlock,
		"CVPixelBufferGetBaseAddressOfPlane": &vt.baseAddress, "CVPixelBufferGetBytesPerRowOfPlane": &vt.bytesPerRow,
		"CVPixelBufferGetWidthOfPlane": &vt.planeWidth, "CVPixelBufferGetHeightOfPlane": &vt.planeHeight,
		"CVPixelBufferGetPixelFormatType": &vt.pixelType, "CVPixelBufferGetPlaneCount": &vt.planeCount,
		"CVPixelBufferGetIOSurface": &vt.ioSurface, "CVImageBufferGetCleanRect": &vt.cleanRect,
		"CVBufferGetAttachment":                          &vt.attachment,
		"CVColorPrimariesGetIntegerCodePointForString":   &vt.primariesCode,
		"CVTransferFunctionGetIntegerCodePointForString": &vt.transferCode,
		"CVYCbCrMatrixGetIntegerCodePointForString":      &vt.matrixCode,
	}, map[string]*uintptr{
		"kCVPixelBufferPixelFormatTypeKey":                   &vt.pixelTypeKey,
		"kCVPixelBufferIOSurfacePropertiesKey":               &vt.ioSurfaceKey,
		"kCVPixelBufferMetalCompatibilityKey":                &vt.metalKey,
		"kCVImageBufferColorPrimariesKey":                    &vt.primariesKey,
		"kCVImageBufferTransferFunctionKey":                  &vt.transferKey,
		"kCVImageBufferYCbCrMatrixKey":                       &vt.matrixKey,
		"kCVImageBufferChromaLocationTopFieldKey":            &vt.chromaKey,
		"kCVImageBufferChromaLocation_Left":                  &vt.chromaLeft,
		"kCVImageBufferChromaLocation_Center":                &vt.chromaCenter,
		"kCVImageBufferChromaLocation_TopLeft":               &vt.chromaTopLeft,
		"kCVImageBufferPixelAspectRatioKey":                  &vt.aspectKey,
		"kCVImageBufferPixelAspectRatioHorizontalSpacingKey": &vt.aspectH,
		"kCVImageBufferPixelAspectRatioVerticalSpacingKey":   &vt.aspectV,
	}, nil)
	open("IOSurface", map[string]*uintptr{"IOSurfaceGetID": &vt.surfaceID}, nil, nil)
	open("VideoToolbox", map[string]*uintptr{
		"VTDecompressionSessionCreate": &vt.sessionCreate, "VTDecompressionSessionDecodeFrame": &vt.sessionDecode,
		"VTDecompressionSessionWaitForAsynchronousFrames":  &vt.sessionWait,
		"VTDecompressionSessionFinishDelayedFrames":        &vt.sessionFinish,
		"VTDecompressionSessionInvalidate":                 &vt.sessionInvalidate,
		"VTDecompressionSessionCanAcceptFormatDescription": &vt.sessionAccepts,
		"VTSessionCopyProperty":                            &vt.sessionCopy,
		"VTIsHardwareDecodeSupported":                      &vt.hardwareSupported,
		"VTRegisterSupplementalVideoDecoderIfAvailable":    &vt.registerSupplemental,
	}, map[string]*uintptr{
		"kVTVideoDecoderSpecification_EnableHardwareAcceleratedVideoDecoder":  &vt.enableHardwareKey,
		"kVTVideoDecoderSpecification_RequireHardwareAcceleratedVideoDecoder": &vt.requireHardwareKey,
		"kVTDecompressionPropertyKey_UsingHardwareAcceleratedVideoDecoder":    &vt.usingHardwareKey,
	}, nil)
	if err != nil {
		return err
	}
	if vt.output, err = ffi.NewCallback(decoded); err != nil {
		return fmt.Errorf("decode: %w", err)
	}
	// VP9, and AV1 where the machine has it, have to be asked for.
	ffi.Call(vt.registerSupplemental, codecVP9Type)
	ffi.Call(vt.registerSupplemental, codecAV1Type)
	return nil
}

func release(object uintptr) {
	if object != 0 {
		ffi.Call(vt.release, object)
	}
}

// dictionary returns a CFDictionary of keys and values in turn, which holds
// them itself. Release it.
func dictionary(pairs ...uintptr) uintptr {
	n := len(pairs) / 2
	keys, values := make([]uintptr, n+1), make([]uintptr, n+1)
	for i := range n {
		keys[i], values[i] = pairs[2*i], pairs[2*i+1]
	}
	return ffi.Call(vt.dictCreate, 0, uintptr(unsafe.Pointer(&keys[0])), uintptr(unsafe.Pointer(&values[0])),
		uintptr(n), vt.keyCallBacks, vt.valueCallBacks)
}

func number(v int32) uintptr {
	return ffi.Call(vt.numberCreate, 0, numberSInt32, uintptr(unsafe.Pointer(&v)))
}

func cfData(b []byte) uintptr {
	return ffi.Call(vt.dataCreate, 0, uintptr(unsafe.Pointer(unsafe.SliceData(b))), uintptr(len(b)))
}

func boolean(v bool) uintptr {
	if v {
		return vt.trueValue
	}
	return vt.falseValue
}

// attached returns a value that is attached to a pixel buffer, 0 if there is
// none. It stays the buffer's.
func attached(buffer, key uintptr) uintptr {
	return ffi.Call(vt.attachment, buffer, key, 0)
}

// codePoint returns the H.273 number of an attached colour, 0 if unknown.
func codePoint(buffer, key, fn uintptr) int {
	v := attached(buffer, key)
	if v == 0 {
		return 0
	}
	n := int(int32(ffi.Call(fn, v)))
	if n == 2 || n < 0 {
		return 0
	}
	return n
}

// dictionaryInt reads a number of a CFDictionary.
func dictionaryInt(dict, key uintptr) int {
	v := ffi.Call(vt.dictGet, dict, key)
	if v == 0 {
		return 0
	}
	var n int32
	ffi.Call(vt.numberValue, v, numberSInt32, uintptr(unsafe.Pointer(&n)))
	return int(n)
}
