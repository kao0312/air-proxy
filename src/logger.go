package proxy

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	colorReset  = "\033[0m"
	colorRed    = "\033[31m"
	colorGreen  = "\033[32m"
	colorYellow = "\033[33m"
	colorBlue   = "\033[34m"
	colorCyan   = "\033[36m"
	colorGray   = "\033[90m"
	colorWhite  = "\033[97m"
)

type LogLevel int

const (
	LevelDebug LogLevel = iota
	LevelInfo
	LevelWarn
	LevelError
)

type Logger struct {
	level LogLevel
	mu    sync.Mutex
}

var Log = &Logger{level: LevelInfo}

func InitLogger() {
	switch strings.ToLower(LogLevelStr) {
	case "debug":
		Log.level = LevelDebug
	case "info":
		Log.level = LevelInfo
	case "warn":
		Log.level = LevelWarn
	case "error":
		Log.level = LevelError
	}
}

func (l *Logger) output(color, level, tag string, format string, args ...interface{}) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := time.Now().Format("15:04:05")
	msg := fmt.Sprintf(format, args...)
	fmt.Fprintf(os.Stdout, "%s%s%s %s%-7s%s %s%-8s%s %s\n",
		colorGray, now, colorReset,
		color, level, colorReset,
		colorWhite, tag, colorReset,
		msg,
	)
}

func (l *Logger) Debug(tag string, format string, args ...interface{}) {
	if l.level <= LevelDebug {
		l.output(colorCyan, "DEBUG", tag, format, args...)
	}
}

func (l *Logger) Info(tag string, format string, args ...interface{}) {
	if l.level <= LevelInfo {
		l.output(colorBlue, "INFO", tag, format, args...)
	}
}

func (l *Logger) Warn(tag string, format string, args ...interface{}) {
	if l.level <= LevelWarn {
		l.output(colorYellow, "WARN", tag, format, args...)
	}
}

func (l *Logger) Error(tag string, format string, args ...interface{}) {
	l.output(colorRed, "ERROR", tag, format, args...)
}

func (l *Logger) Success(tag string, format string, args ...interface{}) {
	l.output(colorGreen, "OK", tag, format, args...)
}
