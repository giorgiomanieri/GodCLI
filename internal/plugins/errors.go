// Package plugins installs, builds, serves and runs GodCLI plugins: a web page
// shown in a sandboxed frame, and an optional local server it talks to
// through GodCLI.
package plugins

import "fmt"

// Error is a failure the interface can show: an HTTP status, a stable code and a message.
type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message }

func errf(status int, code, format string, args ...any) *Error {
	return &Error{Status: status, Code: code, Message: fmt.Sprintf(format, args...)}
}
