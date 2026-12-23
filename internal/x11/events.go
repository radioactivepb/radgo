package x11

// Event codes.
const (
	EvKeyPress        = 2
	EvKeyRelease      = 3
	EvButtonPress     = 4
	EvButtonRelease   = 5
	EvMotionNotify    = 6
	EvEnterNotify     = 7
	EvLeaveNotify     = 8
	EvFocusIn         = 9
	EvFocusOut        = 10
	EvKeymapNotify    = 11
	EvExpose          = 12
	EvUnmapNotify     = 18
	EvMapNotify       = 19
	EvReparentNotify  = 21
	EvConfigureNotify = 22
	EvPropertyNotify  = 28
	EvClientMessage   = 33
	EvMappingNotify   = 34
	GenericEvent      = 35
)

// Code returns an event's code without the SendEvent bit.
func Code(ev []byte) uint8 { return ev[0] & 0x7f }

// InputEvent is a KeyPress, KeyRelease, ButtonPress, ButtonRelease,
// MotionNotify, EnterNotify or LeaveNotify.
type InputEvent struct {
	Detail       uint8 // keycode, button, or crossing detail
	Time         uint32
	Root, Window uint32
	Child        uint32
	RootX, RootY int16
	X, Y         int16
	State        uint16
	Mode         uint8 // crossing events: 0 Normal, 1 Grab, 2 Ungrab
}

// DecodeInput decodes an input or crossing event.
func DecodeInput(ev []byte) InputEvent {
	return InputEvent{
		Detail: ev[1], Time: le.Uint32(ev[4:]), Root: le.Uint32(ev[8:]), Window: le.Uint32(ev[12:]),
		Child: le.Uint32(ev[16:]), RootX: int16(le.Uint16(ev[20:])), RootY: int16(le.Uint16(ev[22:])),
		X: int16(le.Uint16(ev[24:])), Y: int16(le.Uint16(ev[26:])), State: le.Uint16(ev[28:]), Mode: ev[30],
	}
}

// FocusEvent is a FocusIn or FocusOut.
type FocusEvent struct {
	Detail uint8
	Window uint32
	Mode   uint8 // 0 Normal, 1 Grab, 2 Ungrab, 3 WhileGrabbed
}

// DecodeKeymap returns the keys a KeymapNotify says are down, laid out
// as QueryKeymap's: bit kc%8 of byte kc/8 is set for key code kc. The
// event leaves out key codes 0 to 7, which are never used, so byte 0 is
// always 0. The server sends the event right after each FocusIn and
// EnterNotify on a window that selects KeymapStateMask, with the key
// state of that moment.
func DecodeKeymap(ev []byte) [32]byte {
	var keys [32]byte
	copy(keys[1:], ev[1:32])
	return keys
}

// DecodeFocus decodes FocusIn and FocusOut.
func DecodeFocus(ev []byte) FocusEvent {
	return FocusEvent{Detail: ev[1], Window: le.Uint32(ev[4:]), Mode: ev[8]}
}

// ExposeEvent is an Expose.
type ExposeEvent struct {
	Window     uint32
	X, Y, W, H uint16
	Count      uint16
}

// DecodeExpose decodes an Expose.
func DecodeExpose(ev []byte) ExposeEvent {
	return ExposeEvent{le.Uint32(ev[4:]), le.Uint16(ev[8:]), le.Uint16(ev[10:]), le.Uint16(ev[12:]), le.Uint16(ev[14:]), le.Uint16(ev[16:])}
}

// ConfigureEvent is a ConfigureNotify.
type ConfigureEvent struct {
	Event, Window uint32
	X, Y          int16
	W, H          uint16
}

// DecodeConfigure decodes a ConfigureNotify.
func DecodeConfigure(ev []byte) ConfigureEvent {
	return ConfigureEvent{le.Uint32(ev[4:]), le.Uint32(ev[8:]), int16(le.Uint16(ev[16:])), int16(le.Uint16(ev[18:])),
		le.Uint16(ev[20:]), le.Uint16(ev[22:])}
}

// PropertyEvent is a PropertyNotify.
type PropertyEvent struct {
	Window, Atom uint32
	Time         uint32
	Deleted      bool
}

// DecodeProperty decodes a PropertyNotify.
func DecodeProperty(ev []byte) PropertyEvent {
	return PropertyEvent{le.Uint32(ev[4:]), le.Uint32(ev[8:]), le.Uint32(ev[12:]), ev[16] == 1}
}

// ClientMessageEvent is a ClientMessage.
type ClientMessageEvent struct {
	Format uint8
	Window uint32
	Type   uint32
	Data   [5]uint32 // format 32
}

// DecodeClientMessage decodes a ClientMessage.
func DecodeClientMessage(ev []byte) ClientMessageEvent {
	m := ClientMessageEvent{Format: ev[1], Window: le.Uint32(ev[4:]), Type: le.Uint32(ev[8:])}
	for i := range m.Data {
		m.Data[i] = le.Uint32(ev[12+4*i:])
	}
	return m
}

// ShmCompletionEvent is MIT-SHM's completion event.
type ShmCompletionEvent struct {
	Drawable uint32
	Seg      uint32
}

// DecodeShmCompletion decodes an MIT-SHM completion event.
func DecodeShmCompletion(ev []byte) ShmCompletionEvent {
	return ShmCompletionEvent{le.Uint32(ev[4:]), le.Uint32(ev[12:])}
}

// EventWindow returns the window an event is about, for the event types this
// package decodes, or 0.
func EventWindow(ev []byte) uint32 {
	switch Code(ev) {
	case EvKeyPress, EvKeyRelease, EvButtonPress, EvButtonRelease, EvMotionNotify, EvEnterNotify, EvLeaveNotify:
		return le.Uint32(ev[12:])
	case EvFocusIn, EvFocusOut, EvExpose, EvPropertyNotify, EvClientMessage:
		return le.Uint32(ev[4:])
	case EvConfigureNotify, EvMapNotify, EvUnmapNotify, EvReparentNotify:
		return le.Uint32(ev[8:])
	}
	return 0
}
