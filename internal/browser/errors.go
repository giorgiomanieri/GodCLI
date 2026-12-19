package browser

import "net/http"

// Error is a refusal or a failure with the HTTP status and code the routes answer with.
type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message }

func errf(status int, code, msg string) *Error {
	return &Error{Status: status, Code: code, Message: msg}
}

var (
	ErrSessionNotFound = errf(http.StatusNotFound, "SESSION_NOT_FOUND", "no such browser session: use browser_list_sessions")
	ErrTooMany         = errf(http.StatusConflict, "TOO_MANY_SESSIONS", "at most 4 browser sessions at once: close one with browser_close_session")
	ErrProfileInUse    = errf(http.StatusConflict, "PROFILE_IN_USE", "a session is already using this profile")
	ErrProfileInvalid  = errf(http.StatusBadRequest, "PROFILE_INVALID", "a profile name is 1 to 48 letters, digits, '-' or '_'")
	ErrProfileNotFound = errf(http.StatusNotFound, "PROFILE_NOT_FOUND", "no such profile")
	ErrClosed          = errf(http.StatusGone, "SESSION_CLOSED", "the browser of this session closed")
	ErrShutdown        = errf(http.StatusServiceUnavailable, "SHUTTING_DOWN", "GodCLI is closing")
)
