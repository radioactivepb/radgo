//go:build windows

package d3d11

import (
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

var (
	user32Lib            = win32.NewDLL("user32.dll")
	configSizes          = user32Lib.Proc("GetDisplayConfigBufferSizes")
	queryConfig          = user32Lib.Proc("QueryDisplayConfig")
	configInfo           = user32Lib.Proc("DisplayConfigGetDeviceInfo")
	idOutput6            = syscall.GUID{Data1: 0x068346e8, Data2: 0xaaec, Data3: 0x4b84, Data4: [8]byte{0xad, 0xd7, 0x13, 0x7f, 0x51, 0x3f, 0x77, 0xa1}}
	_           [24]byte = [unsafe.Sizeof(whiteLevel{})]byte{}
	_           [84]byte = [unsafe.Sizeof(sourceName{})]byte{}
)

const (
	factoryIsCurrent   = 13 // IDXGIFactory1
	adapterEnumOutputs = 7  // IDXGIAdapter
	outputGetDesc1     = 27 // IDXGIOutput6

	colorPQ2020 = 12 // DXGI_COLOR_SPACE_RGB_FULL_G2084_NONE_P2020: HDR is turned on

	onlyActivePaths = 2
	getSourceName   = 1
	getWhiteLevel   = 11
)

type outputDesc struct {
	Name               [32]uint16
	Desktop            rect
	Attached, Rotation uint32
	Monitor            win32.HMONITOR
	Bits, ColorSpace   uint32
	Primaries          [8]float32
	Min, Max, MaxFull  float32 // cd/m²
}

// configPath is DISPLAYCONFIG_PATH_INFO.
type configPath struct {
	Source struct {
		Adapter          [2]uint32
		ID, Mode, Status uint32
	}
	Target struct {
		Adapter  [2]uint32
		ID, Mode uint32
		_        [8]uint32
	}
	Flags uint32
}

type configMode [64]byte // DISPLAYCONFIG_MODE_INFO

type configHeader struct {
	Type, Size uint32
	Adapter    [2]uint32
	ID         uint32
}

type sourceName struct {
	configHeader
	Name [32]uint16 // such as \\.\DISPLAY1
}

type whiteLevel struct {
	configHeader
	Level uint32 // thousandths of 80 cd/m²
}

// Light is how bright a screen can be.
type Light struct {
	HDR   bool    // it is turned on
	White float64 // cd/m² of white in windows that know nothing of HDR
	Most  float64 // the same for the brightest that the screen can show
}

// Screens finds out how bright screens are. It is not for several goroutines
// at once.
type Screens struct{ factory object }

// Light returns what is known of the screen that has most of a window. A
// call takes a few milliseconds if the screens have changed.
func (s *Screens) Light(hwnd win32.HWND) Light {
	const nearest = 2 // MONITOR_DEFAULTTONEAREST
	o, ok := s.output(win32.MonitorFromWindow(hwnd, nearest))
	if !ok || o.ColorSpace != colorPQ2020 {
		return Light{}
	}
	l := Light{HDR: true, White: 80, Most: float64(o.Max)}
	if w := white(o.Name); w != 0 {
		l.White = float64(w) * 80 / 1000
	}
	return l
}

func (s *Screens) Close() {
	s.factory.release()
	s.factory = 0
}

func (s *Screens) output(m win32.HMONITOR) (o outputDesc, ok bool) {
	if s.factory != 0 && s.factory.call(factoryIsCurrent) == 0 {
		s.Close() // it goes on to tell of the screens that there were
	}
	if s.factory == 0 {
		if createDXGIFactory.Find() != nil {
			return o, false
		}
		r, _, _ := createDXGIFactory.Call(uintptr(unsafe.Pointer(&idFactory1)), uintptr(unsafe.Pointer(&s.factory)))
		if check("CreateDXGIFactory1", r) != nil {
			return o, false
		}
	}
	for i := uintptr(0); !ok; i++ {
		var a object
		if s.factory.try("EnumAdapters1", factoryEnumAdapters1, i, uintptr(unsafe.Pointer(&a))) != nil {
			break
		}
		for k := uintptr(0); !ok; k++ {
			var x object
			if a.try("EnumOutputs", adapterEnumOutputs, k, uintptr(unsafe.Pointer(&x))) != nil {
				break
			}
			if y, err := x.query(&idOutput6); err == nil { // from Windows 10 version 1803 on
				err = y.try("GetDesc1", outputGetDesc1, uintptr(unsafe.Pointer(&o)))
				ok = err == nil && o.Monitor == m
				y.release()
			}
			x.release()
		}
		a.release()
	}
	return o, ok
}

// white returns the level of white that the user has set for a screen with HDR
// (Settings calls it the brightness of SDR content), or 0. Windows tells
// nobody when that changes.
func white(name [32]uint16) uint32 {
	if configSizes.Find() != nil || queryConfig.Find() != nil || configInfo.Find() != nil {
		return 0
	}
	var n, m uint32
	if r, _, _ := configSizes.Call(onlyActivePaths, uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&m))); r != 0 || n == 0 || m == 0 {
		return 0
	}
	paths, modes := make([]configPath, n), make([]configMode, m)
	if r, _, _ := queryConfig.Call(onlyActivePaths, uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&paths[0])),
		uintptr(unsafe.Pointer(&m)), uintptr(unsafe.Pointer(&modes[0])), 0); r != 0 {
		return 0 // the screens change just now
	}
	for _, p := range paths[:min(int(n), len(paths))] {
		s := sourceName{configHeader: configHeader{getSourceName, uint32(unsafe.Sizeof(sourceName{})), p.Source.Adapter, p.Source.ID}}
		if r, _, _ := configInfo.Call(uintptr(unsafe.Pointer(&s))); r != 0 || s.Name != name {
			continue
		}
		w := whiteLevel{configHeader: configHeader{getWhiteLevel, uint32(unsafe.Sizeof(whiteLevel{})), p.Target.Adapter, p.Target.ID}}
		if r, _, _ := configInfo.Call(uintptr(unsafe.Pointer(&w))); r == 0 {
			return w.Level
		}
	}
	return 0
}
