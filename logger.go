package main

import "fmt"

// Logger defines the interface for logging operations
type Logger interface {
	Info(format string, args ...interface{})
	Debug(format string, args ...interface{})
	Warn(format string, args ...interface{})
	Error(format string, args ...interface{})
	Print(format string, args ...interface{})
	Println(msg string)
}

// DefaultLogger implements Logger with standard output
type DefaultLogger struct {
	enabled bool
}

// NewLogger creates a new logger instance
func NewLogger(enabled bool) Logger {
	return &DefaultLogger{enabled: enabled}
}

// Info logs informational messages
func (l *DefaultLogger) Info(format string, args ...interface{}) {
	if l.enabled {
		fmt.Printf(format, args...)
	}
}

// Debug logs debug messages
func (l *DefaultLogger) Debug(format string, args ...interface{}) {
	if l.enabled {
		fmt.Printf(format, args...)
	}
}

// Warn logs warning messages
func (l *DefaultLogger) Warn(format string, args ...interface{}) {
	if l.enabled {
		fmt.Printf(format, args...)
	}
}

// Error logs error messages
func (l *DefaultLogger) Error(format string, args ...interface{}) {
	if l.enabled {
		fmt.Printf(format, args...)
	}
}

// Print logs a formatted message
func (l *DefaultLogger) Print(format string, args ...interface{}) {
	if l.enabled {
		fmt.Printf(format, args...)
	}
}

// Println logs a message with newline
func (l *DefaultLogger) Println(msg string) {
	if l.enabled {
		fmt.Println(msg)
	}
}

// NoOpLogger implements Logger but does nothing
type NoOpLogger struct{}

// NewNoOpLogger creates a logger that discards all output
func NewNoOpLogger() Logger {
	return &NoOpLogger{}
}

func (l *NoOpLogger) Info(format string, args ...interface{})  {}
func (l *NoOpLogger) Debug(format string, args ...interface{}) {}
func (l *NoOpLogger) Warn(format string, args ...interface{})  {}
func (l *NoOpLogger) Error(format string, args ...interface{}) {}
func (l *NoOpLogger) Print(format string, args ...interface{}) {}
func (l *NoOpLogger) Println(msg string)                       {}

