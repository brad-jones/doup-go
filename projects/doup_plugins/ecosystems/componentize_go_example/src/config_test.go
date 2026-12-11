package src

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/brad-jones/doup-go/projects/doup_plugins/ecosystems/componentize_go_example/gen/imports/doup_go_plugin_types"
)

func TestUnknownKeysAreIgnored(t *testing.T) {
	config, err := ParseConfig(`{"another_plugins_key": true}`)
	require.NoError(t, err)
	assert.Nil(t, config.MockDeps)
}

func TestInvalidConfigIsRejected(t *testing.T) {
	for name, raw := range map[string]string{
		"not JSON":      `{`,
		"not an object": `[]`,
		"wrong type":    `{"componentize_go_example_mock_deps": ["a"]}`,
		"empty version": `{"componentize_go_example_mock_deps": {"a": ""}}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseConfig(raw)
			var e *Error
			require.True(t, errors.As(err, &e), "%v", err)
			assert.Equal(t, doup_go_plugin_types.ErrorKind_InvalidConfig, e.Kind)
		})
	}
}
