package src

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/brad-jones/doup-go/projects/doup_plugins/ecosystems/componentize_go_example/gen/imports/doup_go_plugin_types"
)

func TestAPlainErrorIsOther(t *testing.T) {
	guest := ToGuestError(errors.New("boom"))
	assert.Equal(t, doup_go_plugin_types.ErrorKind_Other, guest.Kind)
	assert.Equal(t, "boom", guest.Message)
	assert.Empty(t, guest.Causes)
}

func TestCausesAreFlattenedOutermostFirst(t *testing.T) {
	root := fmt.Errorf("read failed: %w", errors.New("no such file"))
	inner := NewError(doup_go_plugin_types.ErrorKind_Other, "inner", root)
	err := fmt.Errorf("context: %w", NewError(doup_go_plugin_types.ErrorKind_Io, "outer", inner))
	guest := ToGuestError(err)
	assert.Equal(t, doup_go_plugin_types.ErrorKind_Io, guest.Kind)
	assert.Equal(t, "outer", guest.Message)
	assert.Equal(t, []string{"inner", "read failed: no such file"}, guest.Causes)
}
