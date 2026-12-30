//go:build linux

package term

import (
	"context"
	"os"
	"syscall"
	"unsafe"
)

const (
	ioctlReadTermios  = 0x5401 // TCGETS
	ioctlWriteTermios = 0x5402 // TCSETS
)

// IsTTY reports whether stdin and stdout are interactive Linux terminals.
func IsTTY() bool {
	inInfo, err1 := os.Stdin.Stat()
	outInfo, err2 := os.Stdout.Stat()
	if err1 != nil || err2 != nil {
		return false
	}
	return (inInfo.Mode()&os.ModeCharDevice) != 0 && (outInfo.Mode()&os.ModeCharDevice) != 0
}

// EnableVirtualTerminal is a no-op on Linux (ANSI escapes are native).
func EnableVirtualTerminal() func() {
	return func() {}
}

// StartKeyReader places stdin in raw non-blocking termios mode and streams KeyEvents.
func StartKeyReader(ctx context.Context) (<-chan KeyEvent, func(), error) {
	fd := int(os.Stdin.Fd())
	var orig syscall.Termios
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), ioctlReadTermios, uintptr(unsafe.Pointer(&orig))); errno != 0 {
		return nil, func() {}, errno
	}

	raw := orig
	raw.Lflag &^= syscall.ICANON | syscall.ECHO
	raw.Cc[syscall.VMIN] = 0
	raw.Cc[syscall.VTIME] = 1

	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), ioctlWriteTermios, uintptr(unsafe.Pointer(&raw))); errno != 0 {
		return nil, func() {}, errno
	}

	restore := func() {
		_, _, _ = syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), ioctlWriteTermios, uintptr(unsafe.Pointer(&orig)))
	}

	ch := make(chan KeyEvent, 8)
	go func() {
		defer close(ch)
		buf := make([]byte, 1)
		for {
			if ctx.Err() != nil {
				return
			}
			n, err := syscall.Read(fd, buf)
			if err != nil {
				if err == syscall.EINTR || err == syscall.EAGAIN {
					continue
				}
				return
			}
			if n == 0 {
				continue
			}
			if ev := mapByteToKey(buf[0]); ev != KeyNone {
				select {
				case ch <- ev:
				default:
				}
			}
		}
	}()

	return ch, restore, nil
}
