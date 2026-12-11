package src

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestGuestErrorsRebuildTheirCauseChain(t *testing.T) {
	err := &GuestError{
		Kind:    ErrorKindIO,
		Message: "failed to read Cargo.toml",
		Causes:  []string{"permission denied", "os error 13"},
	}

	var chain []string
	for next := error(err); next != nil; next = errors.Unwrap(next) {
		chain = append(chain, next.Error())
	}
	assert.Equal(t, []string{"failed to read Cargo.toml", "permission denied", "os error 13"}, chain)
	assert.NoError(t, (&GuestError{Message: "no causes"}).Unwrap())
}

func TestOnlyAnUnsupportedGuestCallErrorIsUnsupported(t *testing.T) {
	guest := func(kind ErrorKind) error {
		return &GuestCallError{Plugin: "p", Export: "inspect-branches", Err: &GuestError{Kind: kind, Message: "m"}}
	}
	assert.True(t, IsUnsupported(guest(ErrorKindUnsupported)))
	assert.True(t, IsUnsupported(fmt.Errorf("wrapped: %w", guest(ErrorKindUnsupported))))
	assert.False(t, IsUnsupported(guest(ErrorKindHTTP)))
	assert.False(t, IsUnsupported(&ConfigureError{Plugin: "p", Err: &GuestError{Kind: ErrorKindUnsupported}}))
	assert.False(t, IsUnsupported(ErrClosed))
}

func TestErrorsUnwrapToTheirCause(t *testing.T) {
	guest := &GuestError{Kind: ErrorKindInvalidConfig, Message: "bad"}
	var got *GuestError
	assert.ErrorAs(t, &ConfigureError{Plugin: "p", Err: guest}, &got)
	assert.Same(t, guest, got)
	assert.EqualError(t, &ConfigureError{Plugin: "p", Err: guest}, "plugin 'p' rejected its config: bad")
	assert.EqualError(t,
		&NotFoundError{Plugin: "p.wasm", Searched: []string{"/a/p.wasm", "/b/p.wasm"}},
		"plugin 'p.wasm' not found, looked for '/a/p.wasm', '/b/p.wasm'")
	assert.ErrorIs(t, &TrapError{Plugin: "p", Export: "x", Err: ErrClosed}, ErrClosed)
}
