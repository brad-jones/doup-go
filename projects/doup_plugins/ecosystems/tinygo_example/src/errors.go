package src

import (
	"errors"

	"go.bytecodealliance.org/cm"

	"github.com/brad-jones/doup-go/projects/doup_plugins/ecosystems/tinygo_example/gen/doup-go/plugin-sync/types"
)

// Error is an error the host is told the kind of, see ToGuestError.
type Error struct {
	Kind    types.ErrorKind
	Message string
	Err     error
}

func (e *Error) Error() string {
	if e.Err == nil {
		return e.Message
	}
	return e.Message + ": " + e.Err.Error()
}

func (e *Error) Unwrap() error {
	return e.Err
}

// NewError is an *Error of kind, wrapping cause (which may be nil).
func NewError(kind types.ErrorKind, message string, cause error) *Error {
	return &Error{Kind: kind, Message: message, Err: cause}
}

// Unsupported is the error of an optional export the plugin doesn't implement.
func Unsupported(export string) *Error {
	return NewError(types.ErrorKindUnsupported, export+" is not implemented", nil)
}

// ToGuestError flattens err into the WIT guest-error every export returns. Its kind & message are those of the first
// *Error in err's chain (`other` & err's message when there's none) & its causes the messages of what that *Error
// wraps, outermost first.
func ToGuestError(err error) types.GuestError {
	var e *Error
	if !errors.As(err, &e) {
		return types.GuestError{Kind: types.ErrorKindOther, Message: err.Error()}
	}
	var causes []string
	for cause := e.Err; cause != nil; cause = errors.Unwrap(cause) {
		if inner, ok := cause.(*Error); ok {
			causes = append(causes, inner.Message)
			continue
		}
		// A plain error's message already holds everything it wraps.
		causes = append(causes, cause.Error())
		break
	}
	return types.GuestError{Kind: e.Kind, Message: e.Message, Causes: cm.ToList(causes)}
}
