package main

import (
	"encoding/binary"
	"os"
	"sync"
	"syscall"
)

// Linux input key codes
const (
	evKey = 1

	keyEsc       = 1
	keyMinus     = 12
	keyEqual     = 13
	keyBackspace = 14
	keyTab       = 15
	keyQ         = 16
	keyW         = 17
	keyR         = 19
	keyEnter     = 28
	keyA         = 30
	keyS         = 31
	keyD         = 32
	keyF         = 33
	keyG         = 34
	keyX         = 45
	keyZ         = 44
	keyC         = 46
	keySpace     = 57
	keyUp        = 103
	keyLeft      = 105
	keyRight     = 106
	keyDown      = 108
)

type Input struct {
	file   *os.File
	events chan uint16
	stop   chan struct{}
	once   sync.Once
}

func openInput() (*Input, error) {
	candidates := []string{
		"/dev/input/by-path/platform-3f804000.i2c-event",
		"/dev/input/event3",
		"/dev/input/event1",
	}
	var f *os.File
	var err error
	for _, p := range candidates {
		f, err = os.Open(p)
		if err == nil {
			break
		}
	}
	if f == nil {
		return nil, err
	}

	// Best effort EVIOCGRAB so keypresses don't leak into background launcher
	const eviocgrab = 0x40044590
	_, _, _ = syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), eviocgrab, 1)

	in := &Input{
		file:   f,
		events: make(chan uint16, 32),
		stop:   make(chan struct{}),
	}
	go in.loop()
	return in, nil
}

func (in *Input) loop() {
	// struct input_event on 64-bit Linux is 24 bytes:
	// tv_sec (8), tv_usec (8), type (2), code (2), value (4)
	buf := make([]byte, 24)
	for {
		select {
		case <-in.stop:
			return
		default:
		}
		n, err := in.file.Read(buf)
		if err != nil {
			return
		}
		if n < 24 {
			continue
		}
		evType := binary.LittleEndian.Uint16(buf[16:18])
		code := binary.LittleEndian.Uint16(buf[18:20])
		value := int32(binary.LittleEndian.Uint32(buf[20:24]))
		if evType == evKey && (value == 1 || value == 2) {
			select {
			case in.events <- code:
			default:
			}
		}
	}
}

func (in *Input) Poll() (uint16, bool) {
	select {
	case code := <-in.events:
		return code, true
	default:
		return 0, false
	}
}

func (in *Input) Close() {
	in.once.Do(func() {
		close(in.stop)
		if in.file != nil {
			const eviocgrab = 0x40044590
			_, _, _ = syscall.Syscall(syscall.SYS_IOCTL, in.file.Fd(), eviocgrab, 0)
			_ = in.file.Close()
		}
	})
}
