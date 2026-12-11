package src

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/brad-jones/doup-go/projects/doup_plugins/ecosystems/tinygo_example/gen/doup-go/plugin-sync/types"
)

func TestAPlainErrorIsOther(t *testing.T) {
	guest := ToGuestError(errors.New("boom"))
	assert.Equal(t, types.ErrorKindOther, guest.Kind)
	assert.Equal(t, "boom", guest.Message)
	assert.Empty(t, guest.Causes.Slice())
}

func TestCausesAreFlattenedOutermostFirst(t *testing.T) {
	root := fmt.Errorf("read failed: %w", errors.New("no such file"))
	err := fmt.Errorf("context: %w", NewError(types.ErrorKindIO, "outer", NewError(types.ErrorKindOther, "inner", root)))
	guest := ToGuestError(err)
	assert.Equal(t, types.ErrorKindIO, guest.Kind)
	assert.Equal(t, "outer", guest.Message)
	assert.Equal(t, []string{"inner", "read failed: no such file"}, guest.Causes.Slice())
}
