package sound

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/internal/wincom"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// One program's sound on Windows: WASAPI's process loopback, which gives
// what a process and the processes it started play. It is a copy; the
// program is still heard. The device it records from is made for the
// asking and is gone with the program that asked.

const captureHeard = true

var (
	iidIAudioCaptureClient = wincom.MustGUID("{C8ADBD64-E71E-48a0-A4DE-185C395CD317}")
	iidActivateHandler     = wincom.MustGUID("{41D949AB-9862-444A-80F6-C261334DA5EB}")
	mmdevapi               = win32.NewDLL("mmdevapi.dll")
	procActivateAudio      = mmdevapi.Proc("ActivateAudioInterfaceAsync")
)

const (
	slotActivateResult = 3 // IActivateAudioInterfaceAsyncOperation
	slotCaptureBuffer  = 3 // IAudioCaptureClient
	slotCaptureRelease = 4
	slotNextPacketSize = 5

	streamLoopback      = 0x00020000
	bufferSilent        = 0x2
	activateLoopback    = 1 // AUDIOCLIENT_ACTIVATION_TYPE_PROCESS_LOOPBACK
	loopbackIncludeTree = 0

	loopbackDevice = `VAD\Process_Loopback`
	loopbackBuffer = 200 * time.Millisecond
)

// activationParams is AUDIOCLIENT_ACTIVATION_PARAMS for process loopback.
type activationParams struct {
	kind, pid, mode uint32
}

// blobVariant is a PROPVARIANT that holds a BLOB.
type blobVariant struct {
	vt   uint16
	_    [3]uint16
	size uint32
	data *activationParams
}

// activateHandler is the IActivateAudioInterfaceCompletionHandler: its
// one method says that the activation is done.
var activateHandler = &wincom.Interface{
	IID: iidActivateHandler,
	Methods: []any{func(this, op uintptr) uintptr {
		if done, ok := wincom.ObjectState(this).(chan struct{}); ok {
			select {
			case done <- struct{}{}:
			default:
			}
		}
		return 0
	}},
}

// activateLoopbackClient returns an IAudioClient that records what the
// process pid plays. It runs on a COM thread.
func activateLoopbackClient(ctx context.Context, pid int) (uintptr, error) {
	unsupported := func(what string, err error) error {
		return fmt.Errorf("sound: %s, which needs Windows 11 or a late Windows 10: %w: %w", what, errors.ErrUnsupported, err)
	}
	if err := procActivateAudio.Find(); err != nil {
		return 0, unsupported("process loopback", err)
	}
	name, err := syscall.UTF16PtrFromString(loopbackDevice)
	if err != nil {
		return 0, err
	}
	done := make(chan struct{}, 1)
	handler, err := wincom.NewObject(activateHandler, done)
	if err != nil {
		return 0, mediaErr("process loopback", err)
	}
	defer wincom.Release(handler)
	params := &activationParams{activateLoopback, uint32(pid), loopbackIncludeTree}
	variant := &blobVariant{vt: vtBlob, size: uint32(unsafe.Sizeof(*params)), data: params}
	var pin runtime.Pinner
	pin.Pin(params)
	pin.Pin(variant)
	var op uintptr
	r, _, _ := procActivateAudio.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&iidIAudioClient)),
		uintptr(unsafe.Pointer(variant)), handler, uintptr(unsafe.Pointer(&op)))
	if hr := win32.HRESULT(int32(uint32(r))); hr < 0 {
		pin.Unpin()
		return 0, unsupported("activating process loopback", hr)
	}
	defer wincom.Release(op)
	// Windows may read the parameters until it is done, also when this
	// function no longer waits for that.
	completed := make(chan struct{})
	go func() {
		<-done
		pin.Unpin()
		close(completed)
	}()
	select {
	case <-completed:
	case <-ctx.Done():
		// The operation holds the handler until it is done with it.
		return 0, fmt.Errorf("sound: activating process loopback: %w", ctx.Err())
	case <-time.After(comTimeout):
		return 0, mediaErr("activating process loopback", context.DeadlineExceeded)
	}
	var result int32
	var unknown uintptr
	hr := wincom.Call(op, slotActivateResult, uintptr(unsafe.Pointer(&result)), uintptr(unsafe.Pointer(&unknown)))
	if hr >= 0 {
		hr = win32.HRESULT(result)
	}
	if hr < 0 {
		wincom.Release(unknown)
		return 0, unsupported("activating process loopback", hr)
	}
	if unknown == 0 {
		return 0, mediaErr("activating process loopback", errors.New("no audio client"))
	}
	defer wincom.Release(unknown)
	return wincom.QueryInterface(unknown, &iidIAudioClient)
}

// wasapiCapture is a recording loopback stream. Its COM objects are used
// only by functions that th runs.
type wasapiCapture struct {
	cfg config
	out *captureBuffer
	th  *wincom.Thread

	client, reader uintptr // IAudioClient, IAudioCaptureClient
	event          uintptr
	silence        []byte

	waiting sync.WaitGroup
	closing atomic.Bool
}

// openCapture starts recording what the process pid plays.
func openCapture(ctx context.Context, pid int, c config, out *captureBuffer) (func() error, error) {
	proc, err := os.FindProcess(pid)
	if err != nil {
		// Windows calls an ID that no process has a wrong parameter.
		if errors.Is(err, syscall.Errno(87)) {
			err = os.ErrNotExist
		}
		return nil, fmt.Errorf("sound: capturing process %d: %w", pid, err)
	}
	proc.Release()
	th, err := wincom.StartThread(false)
	if err != nil {
		return nil, mediaErr("starting", err)
	}
	b := &wasapiCapture{cfg: c, out: out, th: th}
	if err := th.Run(ctx, func() error { return b.open(ctx, pid) }); err != nil {
		if ctx.Err() != nil {
			go b.close()
			return nil, mediaErr("capturing", ctx.Err())
		}
		b.close()
		return nil, err
	}
	b.waiting.Add(1)
	go b.wait()
	return b.close, nil
}

func (b *wasapiCapture) open(ctx context.Context, pid int) error {
	var err error
	if b.client, err = activateLoopbackClient(ctx, pid); err != nil {
		return err
	}
	wf := waveFormat(b.cfg)
	args := []uintptr{0 /* shared */, streamLoopback | streamEventCallback | streamAutoConvertPCM | streamSRCDefault}
	args = appendInt64(args, int64(loopbackBuffer/hundredNanos))
	args = appendInt64(args, 0) // the period is the engine's
	switch hr := callFormat(b.client, slotInitialize, args, &wf[0]); {
	case hr == hrUnsupportedFormat || hr == hrInvalidArg:
		return fmt.Errorf("sound: capturing %d Hz with %d channels: %w: %w", b.cfg.rate, b.cfg.chans, errors.ErrUnsupported, hr)
	case hr < 0:
		return hrErr("opening the recording stream", hr)
	}
	e, _, err := procCreateEvent.Call(0, 0, 0, 0)
	if e == 0 {
		return mediaErr("making an event", err)
	}
	b.event = e
	if hr := wincom.Call(b.client, slotSetEventHandle, b.event); hr < 0 {
		return hrErr("setting the event", hr)
	}
	if hr := wincom.Call(b.client, slotGetService, uintptr(unsafe.Pointer(&iidIAudioCaptureClient)), uintptr(unsafe.Pointer(&b.reader))); hr < 0 {
		return hrErr("opening the buffer", hr)
	}
	if hr := wincom.Call(b.client, slotStart); hr < 0 {
		return hrErr("starting", hr)
	}
	return nil
}

// wait takes the packets until close.
func (b *wasapiCapture) wait() {
	defer b.waiting.Done()
	for {
		syscall.WaitForSingleObject(syscall.Handle(b.event), 100)
		if b.closing.Load() {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), comTimeout)
		err := b.th.Run(ctx, b.read)
		cancel()
		if err != nil {
			b.out.fail(fmt.Errorf("%w: %w", ErrDeviceLost, err))
			return
		}
	}
}

// read hands over the packets that are there. It runs on th.
func (b *wasapiCapture) read() error {
	for {
		var n uint32
		if hr := wincom.Call(b.reader, slotNextPacketSize, uintptr(unsafe.Pointer(&n))); hr < 0 {
			return hrErr("reading", hr)
		}
		if n == 0 {
			return nil
		}
		var data uintptr
		var got, flags uint32
		hr := wincom.Call(b.reader, slotCaptureBuffer, uintptr(unsafe.Pointer(&data)), uintptr(unsafe.Pointer(&got)),
			uintptr(unsafe.Pointer(&flags)), 0, 0)
		if hr < 0 {
			return hrErr("reading", hr)
		}
		size := int(got) * b.cfg.chans * 4
		if flags&bufferSilent != 0 || data == 0 {
			if len(b.silence) < size {
				b.silence = make([]byte, size)
			}
			b.out.write(b.silence[:size])
		} else {
			b.out.write(unsafe.Slice(win32.FromLParam[byte](data), size))
		}
		if hr := wincom.Call(b.reader, slotCaptureRelease, uintptr(got)); hr < 0 {
			return hrErr("reading", hr)
		}
	}
}

func (b *wasapiCapture) close() error {
	b.closing.Store(true)
	b.waiting.Wait() // it looks every 100 ms
	ctx, cancel := context.WithTimeout(context.Background(), comTimeout)
	defer cancel()
	err := b.th.Run(ctx, func() error {
		if b.client != 0 {
			wincom.Call(b.client, slotStop)
		}
		wincom.Release(b.reader)
		wincom.Release(b.client)
		b.reader, b.client = 0, 0
		if b.event != 0 {
			syscall.CloseHandle(syscall.Handle(b.event))
			b.event = 0
		}
		return nil
	})
	b.th.Close()
	if err != nil {
		return mediaErr("closing the capture", err)
	}
	return nil
}
