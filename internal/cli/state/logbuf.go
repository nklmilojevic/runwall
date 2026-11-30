package state

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const maxLogEntries = 500

// LogLevel filters log verbosity.
type LogLevel int

const (
	LevelDebug LogLevel = iota
	LevelInfo
	LevelWarn
	LevelError
)

// ParseLogLevel parses debug/info/warn/error.
func ParseLogLevel(s string) (LogLevel, error) {
	switch s {
	case "", "info":
		return LevelInfo, nil
	case "debug", "trace":
		return LevelDebug, nil
	case "warn", "warning":
		return LevelWarn, nil
	case "error":
		return LevelError, nil
	default:
		return LevelInfo, fmt.Errorf("unknown log level %q (use debug, info, warn or error)", s)
	}
}

func (l LogLevel) String() string {
	switch l {
	case LevelDebug:
		return "DEBUG"
	case LevelWarn:
		return "WARN"
	case LevelError:
		return "ERROR"
	default:
		return "INFO"
	}
}

// LogEntry is one line stored in the in-memory ring buffer for the Shift-L overlay.
type LogEntry struct {
	At      time.Time
	Level   LogLevel
	Message string
}

// LogBuffer records diagnostic lines in memory and optionally appends to a file.
type LogBuffer struct {
	mu      sync.Mutex
	level   LogLevel
	entries []LogEntry
	file    *os.File
}

// NewLogBuffer creates a LogBuffer. If logPath is non-empty, lines are also appended there.
func NewLogBuffer(logPath string, level LogLevel) *LogBuffer {
	lb := &LogBuffer{level: level}
	if logPath != "" {
		if err := os.MkdirAll(filepath.Dir(logPath), 0o700); err == nil {
			if f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
				lb.file = f
			}
		}
	}
	return lb
}

// Close closes the underlying log file if open.
func (l *LogBuffer) Close() {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		_ = l.file.Close()
		l.file = nil
	}
}

func (l *LogBuffer) add(lvl LogLevel, format string, args ...any) {
	if l == nil || lvl < l.level {
		return
	}
	msg := fmt.Sprintf(format, args...)
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = append(l.entries, LogEntry{At: now, Level: lvl, Message: msg})
	if len(l.entries) > maxLogEntries {
		l.entries = l.entries[len(l.entries)-maxLogEntries:]
	}
	if l.file != nil {
		_, _ = fmt.Fprintf(l.file, "%s [%s] %s\n", now.Format(time.RFC3339), lvl.String(), msg)
	}
}

func (l *LogBuffer) Debugf(format string, args ...any) { l.add(LevelDebug, format, args...) }
func (l *LogBuffer) Infof(format string, args ...any)  { l.add(LevelInfo, format, args...) }
func (l *LogBuffer) Warnf(format string, args ...any)  { l.add(LevelWarn, format, args...) }
func (l *LogBuffer) Errorf(format string, args ...any) { l.add(LevelError, format, args...) }

// Entries returns a copy of recent log entries, oldest first.
func (l *LogBuffer) Entries() []LogEntry {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]LogEntry, len(l.entries))
	copy(out, l.entries)
	return out
}
