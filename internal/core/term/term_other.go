//go:build !linux && !windows

package term

import (
	"bufio"
	"context"
	"os"
)

func IsTTY() bool {
	inInfo, err1 := os.Stdin.Stat()
	outInfo, err2 := os.Stdout.Stat()
	if err1 != nil || err2 != nil {
		return false
	}
	return (inInfo.Mode()&os.ModeCharDevice) != 0 && (outInfo.Mode()&os.ModeCharDevice) != 0
}

func EnableVirtualTerminal() func() {
	return func() {}
}

func StartKeyReader(ctx context.Context) (<-chan KeyEvent, func(), error) {
	ch := make(chan KeyEvent, 8)
	go func() {
		defer close(ch)
		reader := bufio.NewReader(os.Stdin)
		for {
			if ctx.Err() != nil {
				return
			}
			b, err := reader.ReadByte()
			if err != nil {
				return
			}
			if ev := mapByteToKey(b); ev != KeyNone {
				select {
				case ch <- ev:
				default:
				}
			}
		}
	}()
	return ch, func() {}, nil
}
