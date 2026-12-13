package serial_test

import (
	"errors"
	"fmt"
	"log"
	"time"

	"git.radon.win/radon/radlib-go/v2/sys/serial"
)

// Talk to a device at 4800 baud, 7 data bits, even parity, waiting up to
// 300 ms for each reply.
func ExampleOpen() {
	p, err := serial.Open("COM3", &serial.Options{
		BaudRate:    4800,
		DataBits:    7,
		Parity:      serial.Even,
		ReadTimeout: 300 * time.Millisecond,
	})
	if err != nil {
		log.Fatal(err)
	}
	defer p.Close()
	if _, err := p.Write([]byte("\x0400115\x05")); err != nil {
		log.Fatal(err)
	}
	buf := make([]byte, 64)
	n, err := p.Read(buf)
	if errors.Is(err, serial.ErrTimeout) {
		fmt.Println("no reply")
		return
	}
	fmt.Printf("% x\n", buf[:n])
}

// List the ports a user could pick from.
func ExamplePorts() {
	ports, err := serial.Ports()
	if err != nil {
		log.Fatal(err)
	}
	for _, name := range ports {
		fmt.Println(name)
	}
}

// Hold RTS high only while sending, as some RS-485 converters need.
func ExamplePort_SetRTS() {
	p, err := serial.Open("/dev/ttyUSB0", &serial.Options{RTS: serial.LineOff})
	if err != nil {
		log.Fatal(err)
	}
	defer p.Close()
	p.SetRTS(true)
	p.Write([]byte("request"))
	p.Drain()
	p.SetRTS(false)
}
