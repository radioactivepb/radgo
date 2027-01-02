//go:build amd64 || arm64

package d3d12

import (
	"syscall"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

var (
	d3d12Lib               = win32.NewDLL("d3d12.dll")
	dxgiLib                = win32.NewDLL("dxgi.dll")
	createDevice           = d3d12Lib.Proc("D3D12CreateDevice")
	getDebugInterface      = d3d12Lib.Proc("D3D12GetDebugInterface")
	serializeRootSignature = d3d12Lib.Proc("D3D12SerializeRootSignature")
	createDXGIFactory      = dxgiLib.Proc("CreateDXGIFactory1")
	waitForObjects         = win32.NewDLL("kernel32.dll").Proc("WaitForMultipleObjects")
)

var (
	idFactory4       = syscall.GUID{Data1: 0x1bc6ea02, Data2: 0xef36, Data3: 0x464f, Data4: [8]byte{0xbf, 0x0c, 0x21, 0xca, 0x39, 0xe5, 0x16, 0x8a}}
	idAdapter1       = syscall.GUID{Data1: 0x29038f61, Data2: 0x3839, Data3: 0x4626, Data4: [8]byte{0x91, 0xfd, 0x08, 0x68, 0x79, 0x01, 0x1a, 0x05}}
	idDevice         = syscall.GUID{Data1: 0x189819f1, Data2: 0x1db6, Data3: 0x4b57, Data4: [8]byte{0xbe, 0x54, 0x18, 0x21, 0x33, 0x9b, 0x85, 0xf7}}
	idDevice8        = syscall.GUID{Data1: 0x9218e6bb, Data2: 0xf944, Data3: 0x4f7e, Data4: [8]byte{0xa7, 0x5c, 0xb1, 0xb2, 0xc7, 0xb7, 0x01, 0xf3}}
	idQueue          = syscall.GUID{Data1: 0x0ec870a6, Data2: 0x5d7e, Data3: 0x4c22, Data4: [8]byte{0x8c, 0xfc, 0x5b, 0xaa, 0xe0, 0x76, 0x16, 0xed}}
	idAllocator      = syscall.GUID{Data1: 0x6102dee4, Data2: 0xaf59, Data3: 0x4b09, Data4: [8]byte{0xb9, 0x99, 0xb4, 0x4d, 0x73, 0xf0, 0x9b, 0x24}}
	idList           = syscall.GUID{Data1: 0x5b160d0f, Data2: 0xac1b, Data3: 0x4185, Data4: [8]byte{0x8b, 0xa8, 0xb3, 0xae, 0x42, 0xa5, 0xa4, 0x55}}
	idFence          = syscall.GUID{Data1: 0x0a753dcf, Data2: 0xc4d8, Data3: 0x4b91, Data4: [8]byte{0xad, 0xf6, 0xbe, 0x5a, 0x60, 0xd9, 0x5a, 0x76}}
	idResource       = syscall.GUID{Data1: 0x696442be, Data2: 0xa72e, Data3: 0x4059, Data4: [8]byte{0xbc, 0x79, 0x5b, 0x5c, 0x98, 0x04, 0x0f, 0xad}}
	idHeap           = syscall.GUID{Data1: 0x6b3b2502, Data2: 0x6e51, Data3: 0x45b3, Data4: [8]byte{0x90, 0xee, 0x98, 0x84, 0x26, 0x5e, 0x8d, 0xf3}}
	idDescriptorHeap = syscall.GUID{Data1: 0x8efb471d, Data2: 0x616c, Data3: 0x4f49, Data4: [8]byte{0x90, 0xf7, 0x12, 0x7b, 0xb7, 0x63, 0xfa, 0x51}}
	idRootSignature  = syscall.GUID{Data1: 0xc54a6b66, Data2: 0x72df, Data3: 0x4ee8, Data4: [8]byte{0x8b, 0xe5, 0xa9, 0x46, 0xa1, 0x42, 0x92, 0x14}}
	idPipeline       = syscall.GUID{Data1: 0x765a30f3, Data2: 0xf624, Data3: 0x4c6f, Data4: [8]byte{0xa8, 0x28, 0xac, 0xe9, 0x48, 0x62, 0x24, 0x45}}
	idDebug          = syscall.GUID{Data1: 0x344488b7, Data2: 0x6846, Data3: 0x474b, Data4: [8]byte{0xb9, 0x89, 0xf0, 0x27, 0x44, 0x82, 0x45, 0xe0}}
	idInfoQueue      = syscall.GUID{Data1: 0x0742a90b, Data2: 0xc387, Data3: 0x483f, Data4: [8]byte{0xb9, 0x46, 0x30, 0xa7, 0xe4, 0xe6, 0x14, 0x58}}
)

// Slots of the interfaces' methods.
const (
	// IDXGIFactory4
	factoryEnumAdapters1   = 12
	factoryEnumWarpAdapter = 27
	// IDXGIAdapter1
	adapterGetDesc1 = 10
	// ID3DBlob
	blobPointer, blobSize = 3, 4
	// ID3D12Debug
	debugEnable = 3
	// ID3D12InfoQueue
	queueClear, queueGetMessage, queueCount, queuePushFilter = 4, 5, 8, 17

	// ID3D12Device
	devCreateCommandQueue          = 8
	devCreateCommandAllocator      = 9
	devCreateGraphicsPipelineState = 10
	devCreateCommandList           = 12
	devCreateDescriptorHeap        = 14
	devDescriptorIncrement         = 15
	devCreateRootSignature         = 16
	devCreateShaderResourceView    = 18
	devCreateRenderTargetView      = 20
	devCopyDescriptors             = 23
	devGetAllocationInfo           = 25
	devCreateCommittedResource     = 27
	devCreateHeap                  = 28
	devCreatePlacedResource        = 29
	devCreateSharedHandle          = 31
	devOpenSharedHandle            = 32
	devCreateFence                 = 36
	devGetRemovedReason            = 37

	// ID3D12CommandQueue
	cmdExecute, cmdSignal, cmdWait = 10, 14, 15
	// ID3D12CommandAllocator
	allocatorReset = 8
	// ID3D12Fence
	fenceCompleted, fenceSetEvent, fenceSignal = 8, 9, 10
	// ID3D12Resource
	resourceMap, resourceAddress = 8, 11
	// ID3D12DescriptorHeap
	heapCPUStart, heapGPUStart = 9, 10

	// ID3D12GraphicsCommandList
	listClose              = 9
	listReset              = 10
	listDrawInstanced      = 12
	listCopyTextureRegion  = 16
	listSetTopology        = 20
	listSetViewports       = 21
	listSetScissorRects    = 22
	listSetPipeline        = 25
	listBarrier            = 26
	listSetDescriptorHeaps = 28
	listSetRootSignature   = 30
	listSetTable           = 32
	listSetConstants       = 36
	listSetVertexBuffers   = 44
	listSetRenderTargets   = 46
	listClearRenderTarget  = 48
	listDiscardResource    = 51
)

const (
	heapFlagNotZeroed        = 0x1000 // from Windows 10 2004 on
	heapFlagOnlyTextures     = 0x44
	heapFlagOnlyTargets      = 0x84
	resourceFlagRenderTarget = 1
	fenceFlagShared          = 1

	clearColorMismatch = 820 // the ID of a message

	formatUnknown = 0
	formatR32UInt = 42
	formatRGBA16F = 10
	formatRG16    = 35
	formatRG8     = 49
	formatR16     = 56
	formatR8      = 61
	formatBGRA8   = 87

	level11_0 = 0xb000

	heapDefault  = 1
	heapUpload   = 2
	heapReadback = 3

	dimensionBuffer    = 1
	dimensionTexture2D = 3
	layoutRowMajor     = 1 // of buffers

	descriptorsShader = 0
	descriptorsTarget = 2
	shaderVisible     = 1

	topologyStrip     = 5
	topologyTriangles = 3 // of a pipeline

	pitchAlign  = 256 // of the rows of a texture's pixels in a buffer
	offsetAlign = 512 // of their start
)

// The states of a texture.
const (
	stateCommon      = 0
	stateTarget      = 0x4
	stateShader      = 0x80
	stateCopyTo      = 0x400
	stateCopyFrom    = 0x800
	stateGenericRead = 0xac3 // of buffers that the app writes to
)

// Results that mean something else than a mistake.
const outOfMemory = 0x8007000e

type heapProperties struct{ Type, CPUPage, Pool, CreationNode, VisibleNode uint32 }

type heapDesc struct {
	Size       uint64
	Properties heapProperties
	Alignment  uint64
	Flags      uint32
}

type resourceDesc struct {
	Dimension        uint32
	Alignment, Width uint64
	Height           uint32
	Depth, Mips      uint16
	Format           uint32
	Samples, Quality uint32
	Layout, Flags    uint32
}

type clearValue struct {
	Format uint32
	Color  [4]float32
}

type allocationInfo struct{ Size, Alignment uint64 }

type queueDesc struct {
	Type, Priority, Flags, Node uint32
}

type descriptorHeapDesc struct{ Type, N, Flags, Node uint32 }

type resourceView struct {
	Format, Dimension, Mapping           uint32
	_                                    uint32
	MostDetailedMip, Mips, Plane, MinLOD uint32
	_                                    [2]uint32 // other kinds of view are larger, and start at 8
}

type bufferView struct {
	Format, Dimension, Mapping uint32
	First                      uint64
	N, Stride, Flags           uint32
}

type barrier struct {
	Type, Flags uint32
	Resource    object // for an aliasing barrier: before
	// The subresource and the state before, or for an aliasing barrier the
	// resource after.
	Subresource, Before uint32
	After               uint32
	_                   uint32
}

type copyLocation struct {
	Resource object
	Type     uint32 // 0: Subresource, 1: Footprint
	_        uint32
	// A footprint; its Offset is the number of the subresource otherwise.
	Offset                                 uint64
	Format, Width, Height, Depth, RowPitch uint32
	_                                      uint32
}

type vertexBufferView struct {
	Address      uint64
	Size, Stride uint32
}

type descriptorRange struct{ Type, N, Register, Space, Offset uint32 }

type rootParameter struct {
	Type uint32
	_    uint32
	// For a table: the number of ranges and where they are. For constants:
	// register, space and number. For a buffer: register and space.
	A, B       uint32
	C          uintptr
	Visibility uint32
	_          uint32
}

type rootSignatureDesc struct {
	N          uint32
	Parameters uintptr
	Samplers   uint32
	_          uintptr
	Flags      uint32
}

type bytecode struct{ Data, Size uintptr }

type inputElement struct {
	Name                                  uintptr
	Index, Format, Slot, Offset, Class, N uint32
}

type targetBlend struct {
	Enable, Logic, Src, Dst, Op, SrcAlpha, DstAlpha, OpAlpha, LogicOp uint32
	Mask                                                              uint32 // a byte and a gap
}

type pipelineDesc struct {
	Root               object
	VS, PS, DS, HS, GS bytecode
	StreamOutput       struct {
		Declaration uintptr
		N           uint32
		Strides     uintptr
		NStrides    uint32
		Stream      uint32
	}
	AlphaToCoverage, Independent uint32
	Blend                        [8]targetBlend
	SampleMask                   uint32
	Raster                       struct {
		Fill, Cull, FrontCCW, DepthBias, DepthBiasClamp, SlopeBias, DepthClip, Multisample, LineAA, Samples, Conservative uint32
	}
	Depth struct {
		Enable, WriteMask, Func, Stencil, Masks uint32
		Front, Back                             [4]uint32
	}
	Input            uintptr
	NInput           uint32
	_                uint32
	StripCut         uint32
	Topology         uint32
	NTargets         uint32
	TargetFormats    [8]uint32
	DepthFormat      uint32
	Samples, Quality uint32
	Node             uint32
	Cached           bytecode
	Flags            uint32
}

type viewport struct{ X, Y, W, H, MinDepth, MaxDepth float32 }

type rect struct{ Left, Top, Right, Bottom int32 }

type box struct{ Left, Top, Front, Right, Bottom, Back uint32 }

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

// infoFilter is a D3D12_INFO_QUEUE_FILTER that denies message IDs.
type infoFilter struct {
	Allow, Deny struct {
		Categories   uint32
		_            uintptr
		Severities   uint32
		_            uintptr
		IDs          uint32
		PointerToIDs uintptr
	}
}
