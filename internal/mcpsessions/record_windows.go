package mcpsessions

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Windows' own way to record what is being played: WASAPI in loopback on the default output.

var (
	ole32            = windows.NewLazySystemDLL("ole32.dll")
	coCreateInstance = ole32.NewProc("CoCreateInstance")

	clsidDeviceEnumerator = windows.GUID{Data1: 0xBCDE0395, Data2: 0xE52F, Data3: 0x467C, Data4: [8]byte{0x8E, 0x3D, 0xC4, 0x57, 0x92, 0x91, 0x69, 0x2E}}
	iidDeviceEnumerator   = windows.GUID{Data1: 0xA95664D2, Data2: 0x9614, Data3: 0x4F35, Data4: [8]byte{0xA7, 0x46, 0xDE, 0x8D, 0xB6, 0x36, 0x17, 0xE6}}
	iidAudioClient        = windows.GUID{Data1: 0x1CB9AD4C, Data2: 0xDBFA, Data3: 0x4C32, Data4: [8]byte{0xB1, 0x78, 0xC2, 0xF5, 0x68, 0xA7, 0x03, 0xB2}}
	iidCaptureClient      = windows.GUID{Data1: 0xC8ADBD64, Data2: 0xE71E, Data3: 0x48A0, Data4: [8]byte{0xA4, 0xDE, 0x18, 0x5C, 0x39, 0x5C, 0xD3, 0x17}}
)

const (
	clsctxAll = 23
	// Loopback, converted by Windows to the format asked for.
	streamFlags  = 0x00020000 | 0x80000000 | 0x08000000
	bufferLength = 10_000_000 // 1 s, in 100 ns units
	flagSilent   = 2
	noDevice     = 0x80070490
	deviceGone   = 0x88890004
)

// Places in the interfaces' method tables.
const (
	methodRelease       = 2
	enumeratorDefault   = 4
	deviceActivate      = 3
	clientInitialize    = 3
	clientStart         = 10
	clientStop          = 11
	clientGetService    = 14
	captureGetBuffer    = 3
	captureRelease      = 4
	captureNextPacket   = 5
	methodsOfAnyOfThese = 15
)

type comObject struct {
	methods *[methodsOfAnyOfThese]uintptr
}

func (o *comObject) call(method int, args ...uintptr) error {
	hr, _, _ := syscall.SyscallN(o.methods[method], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return result(hr)
}

func (o *comObject) release() { o.call(methodRelease) }

func result(hr uintptr) error {
	switch code := uint32(hr); {
	case int32(code) >= 0:
		return nil
	case code == noDevice:
		return errors.New("there is no sound output")
	case code == deviceGone:
		return errors.New("the sound output changed meanwhile")
	default:
		return fmt.Errorf("Windows error 0x%08X", code)
	}
}

// waveFormat is WAVEFORMATEX, which Windows packs in 18 bytes: the padding after it is not read.
type waveFormat struct {
	Tag, Channels     uint16
	Rate, BytesPerSec uint32
	BlockAlign, Bits  uint16
	ExtraSize         uint16
}

// recordOutput records the default output for length, as 16-bit stereo at pcmRate.
func recordOutput(ctx context.Context, length time.Duration) ([]byte, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); err == nil || errors.Is(err, syscall.Errno(windows.S_FALSE)) {
		defer windows.CoUninitialize()
	}

	var devices, device, client, capture *comObject
	hr, _, _ := coCreateInstance.Call(uintptr(unsafe.Pointer(&clsidDeviceEnumerator)), 0, clsctxAll,
		uintptr(unsafe.Pointer(&iidDeviceEnumerator)), uintptr(unsafe.Pointer(&devices)))
	if err := result(hr); err != nil {
		return nil, err
	}
	defer devices.release()
	if err := devices.call(enumeratorDefault, 0, 0, uintptr(unsafe.Pointer(&device))); err != nil {
		return nil, err
	}
	defer device.release()
	if err := device.call(deviceActivate, uintptr(unsafe.Pointer(&iidAudioClient)), clsctxAll, 0, uintptr(unsafe.Pointer(&client))); err != nil {
		return nil, err
	}
	defer client.release()
	format := waveFormat{Tag: 1, Channels: 2, Rate: pcmRate, BytesPerSec: pcmBytesPerSecond, BlockAlign: pcmFrame, Bits: 16}
	if err := client.call(clientInitialize, 0, streamFlags, bufferLength, 0, uintptr(unsafe.Pointer(&format)), 0); err != nil {
		return nil, err
	}
	if err := client.call(clientGetService, uintptr(unsafe.Pointer(&iidCaptureClient)), uintptr(unsafe.Pointer(&capture))); err != nil {
		return nil, err
	}
	defer capture.release()
	if err := client.call(clientStart); err != nil {
		return nil, err
	}
	defer client.call(clientStop)

	want := int(length.Seconds()*pcmRate) * pcmFrame
	pcm := make([]byte, 0, want)
	began := time.Now()
	for time.Since(began) < length+100*time.Millisecond {
		select {
		case <-ctx.Done():
			return nil, errors.New("it was stopped")
		case <-time.After(20 * time.Millisecond):
		}
		for {
			var frames uint32
			if err := capture.call(captureNextPacket, uintptr(unsafe.Pointer(&frames))); err != nil {
				return nil, err
			}
			if frames == 0 {
				break
			}
			var data *byte
			var flags uint32
			if err := capture.call(captureGetBuffer, uintptr(unsafe.Pointer(&data)), uintptr(unsafe.Pointer(&frames)), uintptr(unsafe.Pointer(&flags)), 0, 0); err != nil {
				return nil, err
			}
			if size := int(frames) * pcmFrame; flags&flagSilent != 0 || data == nil {
				pcm = append(pcm, make([]byte, size)...)
			} else {
				pcm = append(pcm, unsafe.Slice(data, size)...)
			}
			if err := capture.call(captureRelease, uintptr(frames)); err != nil {
				return nil, err
			}
		}
		// While nothing plays Windows sends nothing: the pause is kept, or two sounds would touch.
		if due := int((time.Since(began)-300*time.Millisecond).Seconds()*pcmRate) * pcmFrame; len(pcm) < due {
			pcm = append(pcm, make([]byte, due-len(pcm))...)
		}
	}
	return pcm[:min(len(pcm), want)], nil
}
