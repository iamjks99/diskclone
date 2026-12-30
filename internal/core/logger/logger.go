package logger

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"diskclone/internal/core/ioops"
	"diskclone/internal/core/sysinfo"
)

const maxRingEntries = 100

// Level represents log severity.
type Level string

const (
	LevelInfo  Level = "INFO"
	LevelWarn  Level = "WARN"
	LevelError Level = "ERROR"
	LevelState Level = "STATE"
)

// Entry is a single structured log record retained in memory for UI display.
type Entry struct {
	Time    time.Time
	Level   Level
	Message string
}

// Logger writes timestamped UTF-8 logs directly into the destination folder.
type Logger struct {
	mu      sync.Mutex
	file    *os.File
	logPath string
	ring    []Entry
	onLine  func(Entry)
}

// New creates or appends to diskclone.log inside dstDir.
func New(dstDir string) (*Logger, error) {
	if err := os.MkdirAll(sysinfo.LongPath(dstDir), 0o755); err != nil {
		return nil, fmt.Errorf("대상 폴더 생성 실패: %w", err)
	}
	logPath := filepath.Join(dstDir, sysinfo.LogFileName)
	f, err := os.OpenFile(sysinfo.LongPath(logPath), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, fmt.Errorf("로그 파일 열기 실패 (%s): %w", logPath, err)
	}

	l := &Logger{
		file:    f,
		logPath: logPath,
		ring:    make([]Entry, 0, maxRingEntries),
	}
	l.writeRaw(fmt.Sprintf("\n==================== DISKCLONE SESSION %s ====================\n",
		time.Now().Format("2006-01-02 15:04:05")))
	return l, nil
}

// Path returns the absolute path of the destination log file.
func (l *Logger) Path() string {
	return l.logPath
}

// SetCallback registers an optional hook called on every logged entry.
func (l *Logger) SetCallback(fn func(Entry)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.onLine = fn
}

func (l *Logger) writeRaw(s string) {
	if l.file != nil {
		_, _ = l.file.WriteString(s)
		_ = l.file.Sync()
	}
}

func (l *Logger) logf(level Level, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	now := time.Now()
	entry := Entry{Time: now, Level: level, Message: msg}
	line := fmt.Sprintf("[%s] [%-5s] %s\n", now.Format("2006-01-02 15:04:05"), level, msg)

	l.mu.Lock()
	if l.file != nil {
		_, _ = l.file.WriteString(line)
		if level == LevelError || level == LevelWarn || level == LevelState {
			_ = l.file.Sync()
		}
	}
	if len(l.ring) >= maxRingEntries {
		copy(l.ring, l.ring[1:])
		l.ring[len(l.ring)-1] = entry
	} else {
		l.ring = append(l.ring, entry)
	}
	cb := l.onLine
	l.mu.Unlock()

	if cb != nil {
		cb(entry)
	}
}

func (l *Logger) Info(format string, args ...any)  { l.logf(LevelInfo, format, args...) }
func (l *Logger) Warn(format string, args ...any)  { l.logf(LevelWarn, format, args...) }
func (l *Logger) Error(format string, args ...any) { l.logf(LevelError, format, args...) }
func (l *Logger) State(format string, args ...any) { l.logf(LevelState, format, args...) }

// Recent returns the last n log entries from the ring buffer.
func (l *Logger) Recent(n int) []Entry {
	l.mu.Lock()
	defer l.mu.Unlock()
	if n <= 0 || len(l.ring) == 0 {
		return nil
	}
	if n > len(l.ring) {
		n = len(l.ring)
	}
	out := make([]Entry, n)
	copy(out, l.ring[len(l.ring)-n:])
	return out
}

// Sync flushes buffered log writes to disk.
func (l *Logger) Sync() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		_ = l.file.Sync()
	}
}

// Close flushes and closes the destination log file.
func (l *Logger) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file == nil {
		return nil
	}
	_ = l.file.Sync()
	err := l.file.Close()
	l.file = nil
	return err
}

// WriteReport atomically writes the verification summary report into dstDir.
func WriteReport(dstDir string, content string) (string, error) {
	reportPath := filepath.Join(dstDir, sysinfo.ReportFileName)
	if err := ioops.AtomicWriteBytes(reportPath, []byte(content)); err != nil {
		return "", err
	}
	return reportPath, nil
}
