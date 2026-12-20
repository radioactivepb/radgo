package x11test

// SetupReply returns the server's answer to the connection setup: one
// screen (root 0x100, colormap 0x20, 1024x768) with one depth-24
// TrueColor visual (0x21) at 32 bits per pixel, LSBFirst images,
// keycodes 8 to 255, resource ids from 0x00400000 under mask
// 0x001fffff, and a maximum request length of 0xffff units.
func SetupReply() []byte {
	var b []byte
	u8 := func(v uint8) { b = append(b, v) }
	u16 := func(v uint16) { b = le.AppendUint16(b, v) }
	u32 := func(v uint32) { b = le.AppendUint32(b, v) }
	pad := func(n int) { b = append(b, make([]byte, n)...) }
	u32(11)         // release
	u32(0x00400000) // id base
	u32(0x001fffff) // id mask
	u32(0)          // motion buffer
	vendor := "Test"
	u16(uint16(len(vendor)))
	u16(0xffff) // max request length
	u8(1)       // screens
	u8(1)       // formats
	u8(0)       // image byte order: LSBFirst
	u8(0)       // bitmap bit order
	u8(32)      // scanline unit
	u8(32)      // scanline pad
	u8(8)       // min keycode
	u8(255)     // max keycode
	pad(4)
	b = append(b, vendor...)
	u8(24) // format: depth 24, 32 bpp, pad 32
	u8(32)
	u8(32)
	pad(5)
	u32(0x100) // root
	u32(0x20)  // colormap
	u32(0xffffff)
	u32(0)
	u32(0)
	u16(1024)
	u16(768)
	u16(270)
	u16(203)
	u16(1)
	u16(1)
	u32(0x21) // root visual
	u8(0)
	u8(0)
	u8(24) // root depth
	u8(1)  // depths
	u8(24)
	u8(0)
	u16(1) // visuals
	pad(4)
	u32(0x21)
	u8(4) // TrueColor
	u8(8)
	u16(256)
	u32(0xff0000)
	u32(0xff00)
	u32(0xff)
	pad(4)
	hdr := []byte{1, 0, 11, 0, 0, 0, 0, 0}
	le.PutUint16(hdr[6:], uint16(len(b)/4))
	return append(hdr, b...)
}
