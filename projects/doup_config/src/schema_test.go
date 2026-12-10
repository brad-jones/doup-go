package src

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSchemaErrorsAreMaskedAndPointAtTheViolation(t *testing.T) {
	for _, tc := range []struct {
		name, config, pointer, message string
	}{
		{
			name:    "pattern",
			config:  `{"platform": {"use": "secret value"}, "ecosystems": [{"use": "doup:a"}]}`,
			pointer: "/platform/use",
		},
		{
			name:    "type",
			config:  `{"platform": {"use": "doup:a", "with": "secret value"}, "ecosystems": [{"use": "doup:a"}]}`,
			pointer: "/platform/with",
			message: "value must be of type object",
		},
		{
			name:    "additional property",
			config:  `{"platform": {"use": "doup:a"}, "ecosystems": [{"use": "doup:a"}], "nope": "secret value"}`,
			message: `additional properties 'nope' not allowed`,
		},
		{
			name:    "required",
			config:  `{"ecosystems": [{"use": "doup:a"}]}`,
			message: `missing property 'platform'`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validateSchema(repoKind.schema, jsonValue(t, tc.config))
			var schemaErr *SchemaError
			require.ErrorAs(t, err, &schemaErr)
			assert.Equal(t, tc.pointer, schemaErr.Pointer)
			if tc.message != "" {
				assert.Equal(t, tc.message, schemaErr.Message)
			}
			assert.NotContains(t, err.Error(), "secret value")
		})
	}
}
