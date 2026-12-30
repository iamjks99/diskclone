//go:build windows

package term

import (
	"context"
	"os"
	"syscall"
	"unsafe"
)

var (
	kernel32                = syscall.NewLazyDLL("kernel32.dll")
	procGetStdHandle        = kernel32.NewProc("GetStdHandle")
	procGetConsoleMode      = kernel32.NewProc("GetConsoleMode")
	procSetConsoleMode      = kernel32.NewProc("SetConsoleMode")
	procReadConsoleInputW   = kernel32.NewProc("ReadConsoleInputW")
	procWaitForSingleObject = kernel32.NewProc("WaitForSingleObject")
)

const (
	stdInputHandle                  = ^uintptr(10) + 1 // -10
	stdOutputHandle                 = ^uintptr(11) + 1 // -11
	enableVirtualTerminalProcessing = 0x0004
	enableProcessedOutput           = 0x0001
	enableLineInput                 = 0x0002
	enableEchoInput                 = 0x0004
	enableProcessedInput            = 0x0001
	keyEventType                    = 0x0001
	waitObject0                     = 0x00000000
)

type winInputRecord struct {
	EventType uint16
	_         uint16
	KeyDown   int32
	RepeatCnt uint16
	VirtKey   uint16
	VirtScan  uint16
	UnicodeCh uint16
	CtrlState uint32
}

// IsTTY reports whether stdin and stdout are interactive Windows consoles.
func IsTTY() bool {
	inInfo, err1 := os.Stdin.Stat()
	outInfo, err2 := os.Stdout.Stat()
	if err1 != nil || err2 != nil {
		return false
	}
	return (inInfo.Mode()&os.ModeCharDevice) != 0 && (outInfo.Mode()&os.ModeCharDevice) != 0
}

// EnableVirtualTerminal enables ANSI escape rendering on Windows 10/11 consoles.
func EnableVirtualTerminal() func() {
	hOut, _, _ := procGetStdHandle.Call(stdOutputHandle)
	if hOut == 0 || hOut == ^uintptr(0) {
		return func() {}
	}
	var origMode uint32
	ret, _, _ := procGetConsoleMode.Call(hOut, uintptr(unsafe.Pointer(&origMode)))
	if ret == 0 {
		return func() {}
	}
	newMode := origMode | enableVirtualTerminalProcessing | enableProcessedOutput
	_, _, _ = procSetConsoleMode.Call(hOut, uintptr(newMode))
	return func() {
		_, _, _ = procSetConsoleMode.Call(hOut, uintptr(origMode))
	}
}

// StartKeyReader reads single keypresses via Windows Console API without Enter.
func StartKeyReader(ctx context.Context) (<-chan KeyEvent, func(), error) {
	hIn, _, _ := procGetStdHandle.Call(stdInputHandle)
	if hIn == 0 || hIn == ^uintptr(0) {
		return nil, func() {}, syscall.EINVAL
	}
	var origMode uint32
	ret, _, err := procGetConsoleMode.Call(hIn, uintptr(unsafe.Pointer(&origMode)))
	if ret == 0 {
		return nil, func() {}, err
	}

	newMode := (origMode &^ (enableLineInput | enableEchoInput)) | enableProcessedInput
	_, _, _ = procSetConsoleMode.Call(hIn, uintptr(newMode))

	restore := func() {
		_, _, _ = procSetConsoleMode.Call(hIn, uintptr(origMode))
	}

	ch := make(chan KeyEvent, 8)
	go func() {
		defer close(ch)
		var rec winInputRecord
		var numRead uint32
		for {
			if ctx.Err() != nil {
				return
			}
			w, _, _ := procWaitForSingleObject.Call(hIn, 100)
			if w != waitObject0 {
				continue
			}
			r, _, _ := procReadConsoleInputW.Call(hIn, uintptr(unsafe.Pointer(&rec)), 1, uintptr(unsafe.Pointer(&numRead)))
			if r == 0 || numRead == 0 {
				continue
			}
			if rec.EventType != keyEventType || rec.KeyDown == 0 {
				continue
			}
			if rec.UnicodeCh > 0 && rec.UnicodeCh < 128 {
				if ev := mapByteToKey(byte(rec.UnicodeCh)); ev != KeyNone {
					select {
					case ch <- ev:
					default:
					}
				}
			}
		}
	}()

	return ch, restore, nil
}
