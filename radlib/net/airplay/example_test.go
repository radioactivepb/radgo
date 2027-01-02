package airplay_test

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"strconv"
	"time"

	"git.radon.win/radon/radgo/radlib/auth/homekit"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/net/airplay"
	"git.radon.win/radon/radgo/radlib/sys/sound"
)

// Play a file of raw sound on the first speaker that is found.
func Example() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	found, err := airplay.Browse(ctx)
	if err != nil {
		fmt.Println(err)
		return
	}
	var device airplay.Device
	for list := range found {
		if len(list) > 0 {
			device = list[0]
			break
		}
	}
	s := airplay.NewSender(airplay.NewIdentity(), &airplay.Options{Name: "Example"})
	defer s.Close()
	if _, err := s.Connect(ctx, device, &airplay.ConnectOptions{Volume: 0.2}); err != nil {
		fmt.Println(err)
		return
	}
	f, err := os.Open("sound.pcm") // 44.1 kHz, 16 bit, stereo
	if err != nil {
		fmt.Println(err)
		return
	}
	defer f.Close()
	if _, err := io.Copy(s, f); err != nil {
		fmt.Println(err)
		return
	}
	_ = s.Drain(ctx)
}

// Pair with a speaker that wants a PIN, and keep what is needed to connect the
// next time.
func ExampleStartPairing() {
	ctx := context.Background()
	id := airplay.NewIdentity() // or the one that was kept
	var device airplay.Device   // from Browse

	s := airplay.NewSender(id, nil)
	defer s.Close()
	_, err := s.Connect(ctx, device, nil)
	if !errors.Is(err, airplay.ErrPairing) {
		return
	}
	p, err := airplay.StartPairing(ctx, device, id)
	if err != nil {
		fmt.Println(err)
		return
	}
	var pin string
	fmt.Print("The PIN on the screen: ")
	_, _ = fmt.Scanln(&pin)
	peer, err := p.Finish(ctx, pin)
	if err != nil {
		fmt.Println(err)
		return
	}
	b, _ := json.Marshal(struct {
		ID   *homekit.Identity // a secret
		Peer *homekit.Peer
	}{id, peer})
	_ = os.WriteFile("speaker.json", b, 0o600)
	_, _ = s.Connect(ctx, device, &airplay.ConnectOptions{Peer: peer, Volume: 0.2})
}

// Play the sound of another program, here the process given on the command
// line, on a speaker. The capture is asked for the Sender's rate and channels,
// so only the samples have to be turned into 16 bit.
func ExampleSender_Write() {
	pid, err := strconv.Atoi(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()
	var device airplay.Device // from Browse

	s := airplay.NewSender(airplay.NewIdentity(), &airplay.Options{Live: true})
	defer s.Close()
	if _, err := s.Connect(ctx, device, &airplay.ConnectOptions{Volume: 0.2}); err != nil {
		log.Fatal(err)
	}
	c, err := sound.CaptureProgram(ctx, pid, &sound.CaptureOptions{
		Format: audio.Format{SampleRate: airplay.SampleRate, Channels: airplay.Channels},
	})
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()

	in := make([]float32, airplay.Channels*airplay.SampleRate/100) // 10 ms
	out := make([]byte, 2*len(in))
	for {
		n, err := c.ReadFloat32(in)
		for i, v := range in[:n] {
			x := max(-32768, min(32767, math.Round(float64(v)*32768)))
			binary.LittleEndian.PutUint16(out[2*i:], uint16(int16(x)))
		}
		if _, err := s.Write(out[:2*n]); err != nil {
			log.Fatal(err)
		}
		if err != nil {
			log.Fatal(err)
		}
	}
}

// Jump to another place in the music.
func ExampleSender_Flush() {
	s := airplay.NewSender(airplay.NewIdentity(), nil)
	defer s.Close()
	_, _ = s.Write(make([]byte, 4*airplay.SampleRate)) // a second of sound
	s.Flush()
	fmt.Println(s.Position())
	// Output: 0
}
