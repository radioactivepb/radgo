//go:build windows

package d3d11

import (
	"syscall"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

var (
	d3d11Lib          = win32.NewDLL("d3d11.dll")
	dxgiLib           = win32.NewDLL("dxgi.dll")
	createDevice      = d3d11Lib.Proc("D3D11CreateDevice")
	createDXGIFactory = dxgiLib.Proc("CreateDXGIFactory1")
	waitForObjects    = win32.NewDLL("kernel32.dll").Proc("WaitForMultipleObjects")
)

// The interfaces that are asked for by their number.
var (
	idFactory1     = syscall.GUID{Data1: 0x770aae78, Data2: 0xf26f, Data3: 0x4dba, Data4: [8]byte{0xa8, 0x29, 0x25, 0x3c, 0x83, 0xd1, 0xb3, 0x87}}
	idDXGIDevice   = syscall.GUID{Data1: 0x05008617, Data2: 0xfbfd, Data3: 0x4051, Data4: [8]byte{0xa7, 0x90, 0x14, 0x48, 0x84, 0xb4, 0xf6, 0xa9}} // IDXGIDevice2
	idContext1     = syscall.GUID{Data1: 0xbb2c6faa, Data2: 0xb5fb, Data3: 0x4082, Data4: [8]byte{0x8e, 0x6b, 0x38, 0x8b, 0x8c, 0xfa, 0x90, 0xe1}}
	idFactory2     = syscall.GUID{Data1: 0x50c83a1c, Data2: 0xe072, Data3: 0x4c48, Data4: [8]byte{0x87, 0xb0, 0x36, 0x30, 0xfa, 0x36, 0xa6, 0xd0}}
	idTexture2D    = syscall.GUID{Data1: 0x6f15aaf2, Data2: 0xd208, Data3: 0x4e89, Data4: [8]byte{0x9a, 0xb4, 0x48, 0x95, 0x35, 0xd3, 0x4f, 0x9c}}
	idFactoryMedia = syscall.GUID{Data1: 0x41e7d1f2, Data2: 0xa591, Data3: 0x4f7b, Data4: [8]byte{0xa2, 0xe5, 0xfa, 0x9c, 0x84, 0x3e, 0x1c, 0x12}}
	idInfoQueue    = syscall.GUID{Data1: 0x6543dbb6, Data2: 0x1b48, Data3: 0x42f5, Data4: [8]byte{0xab, 0x82, 0xe9, 0x7e, 0xc7, 0x43, 0x26, 0xf6}}
)

// Slots of the interfaces' methods.
const (
	// IDXGIObject
	dxgiGetParent = 6
	// IDXGIFactory2
	factoryMakeWindowAssociation  = 8
	factoryEnumAdapters1          = 12
	factoryCreateSwapChainForHwnd = 15
	// IDXGIFactoryMedia
	mediaCreateSwapChain = 3 // CreateSwapChainForCompositionSurfaceHandle
	// IDXGIAdapter1
	adapterGetDesc1 = 10
	// IDXGIDevice2
	dxgiGetAdapter      = 7
	dxgiEnqueueSetEvent = 16
	// IDXGISwapChain1
	swapGetBuffer     = 9
	swapResizeBuffers = 13
	swapPresent1      = 22
	// ID3D11InfoQueue
	queueClear, queueGetMessage, queueCount = 4, 5, 8

	// ID3D11Device
	devCreateBuffer             = 3
	devCreateTexture2D          = 5
	devCreateShaderResourceView = 7
	devCreateRenderTargetView   = 9
	devCreateInputLayout        = 11
	devCreateVertexShader       = 12
	devCreatePixelShader        = 15
	devCreateBlendState         = 20
	devCreateRasterizerState    = 22
	devCreateSamplerState       = 23
	devCreateQuery              = 24
	devGetRemovedReason         = 39

	dxgiSetMaximumFrameLatency = 12

	// ID3D11DeviceContext1
	ctxVSSetConstantBuffers  = 7
	ctxPSSetShaderResources  = 8
	ctxPSSetShader           = 9
	ctxPSSetSamplers         = 10
	ctxVSSetShader           = 11
	ctxMap                   = 14
	ctxUnmap                 = 15
	ctxPSSetConstantBuffers  = 16
	ctxIASetInputLayout      = 17
	ctxIASetVertexBuffers    = 18
	ctxDrawInstanced         = 21
	ctxIASetTopology         = 24
	ctxBegin                 = 27
	ctxEnd                   = 28
	ctxGetData               = 29
	ctxOMSetRenderTargets    = 33
	ctxOMSetBlendState       = 35
	ctxRSSetState            = 43
	ctxRSSetViewports        = 44
	ctxRSSetScissorRects     = 45
	ctxCopySubresourceRegion = 46
	ctxUpdateSubresource     = 48
	ctxClearRenderTargetView = 50
	ctxClearState            = 110
	ctxFlush                 = 111
	ctxDiscardView           = 118

	// ID3DBlob
	blobPointer, blobSize = 3, 4
)

const (
	formatRGBA16F = 10
	formatR32UInt = 42
	formatRG16    = 35
	formatRG8     = 49
	formatR16     = 56
	formatR8      = 61
	formatBGRA8   = 87

	usageDefault = 0
	usageDynamic = 2
	usageStaging = 3

	bindVertex   = 0x1
	bindConstant = 0x4
	bindShader   = 0x8
	bindTarget   = 0x20

	cpuWrite = 0x10000
	cpuRead  = 0x20000

	miscStructured = 0x40

	mapRead    = 1
	mapDiscard = 4

	createBGRA  = 0x20
	createDebug = 0x2

	driverUnknown = 0 // for a given adapter
	driverWARP    = 5 // Microsoft's program that stands for a card

	level11_0 = 0xb000
	level11_1 = 0xb100

	topologyStrip = 5

	usageBackBuffer          = 0x20 // DXGI_USAGE_RENDER_TARGET_OUTPUT
	swapEffectSequential     = 1
	swapEffectFlipSequential = 3
	alphaIgnore              = 3

	noWindowChanges = 1
	noAltEnter      = 2
)

// Results that mean something else than a mistake.
const (
	outOfMemory      = 0x8007000e
	statusOccluded   = 0x087a0001 // no error
	notFound         = 0x887a0002 // DXGI_ERROR_NOT_FOUND
	sdkLayersMissing = 0x887a002d

	deviceRemoved       = 0x887a0005
	deviceHung          = 0x887a0006
	deviceReset         = 0x887a0007
	driverInternalError = 0x887a0020
)

type textureDesc struct {
	Width, Height, MipLevels, ArraySize, Format, Samples, Quality, Usage, Bind, CPU, Misc uint32
}

type bufferDesc struct{ Size, Usage, Bind, CPU, Misc, Stride uint32 }

type swapChainDesc struct {
	Width, Height, Format, Stereo, Samples, Quality, Usage, Buffers, Scaling, Effect, Alpha, Flags uint32
}

type presentParameters struct {
	N          uint32
	Dirty      uintptr // to N rects; none means everything
	ScrollRect uintptr
	ScrollBy   uintptr
}

type inputElement struct {
	Name                                  uintptr
	Index, Format, Slot, Offset, Class, N uint32
}

type rasterizerDesc struct {
	Fill, Cull, FrontCCW, DepthBias, DepthBiasClamp, SlopeBias, DepthClip, Scissor, Multisample, LineAA uint32
}

type samplerDesc struct {
	Filter, U, V, W, LODBias, Anisotropy, Compare uint32
	Border                                        [4]float32
	MinLOD, MaxLOD                                float32
}

type blendDesc struct {
	AlphaToCoverage, Independent uint32
	Targets                      [8]struct{ Enable, Src, Dst, Op, SrcAlpha, DstAlpha, OpAlpha, Mask uint32 }
}

type viewport struct{ X, Y, W, H, MinDepth, MaxDepth float32 }

type rect struct{ Left, Top, Right, Bottom int32 }

type box struct{ Left, Top, Front, Right, Bottom, Back uint32 }

type mapped struct {
	Data                 uintptr
	RowPitch, DepthPitch uint32
}

type adapterDesc struct {
	Name                                 [128]uint16
	Vendor, Device, SubSys, Revision     uint32
	VideoMemory, SystemMemory, SharedMem uintptr
	LUID                                 [2]uint32
	Flags                                uint32
}

type infoMessage struct {
	Category, Severity, ID uint32
	Description            uintptr
	Length                 uintptr
}
