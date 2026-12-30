package term

// KeyEvent represents a decoded low-level keyboard control input.
type KeyEvent int

const (
	KeyNone KeyEvent = iota
	KeyToggleStopStart
	KeyStop
	KeyStart
	KeyQuit
)

func mapByteToKey(b byte) KeyEvent {
	switch b {
	case 's', 'S', ' ':
		return KeyToggleStopStart
	case 'p', 'P':
		return KeyStop
	case 'r', 'R':
		return KeyStart
	case 'q', 'Q', 3: // 3 = Ctrl+C in raw mode
		return KeyQuit
	default:
		return KeyNone
	}
}
