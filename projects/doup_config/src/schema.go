package src

import (
	"bytes"
	"errors"
	"fmt"
	"math/big"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
)

var printer = message.NewPrinter(language.English)

// compileSchema compiles an embedded schema, panicking if it's invalid as that's a bug in this module.
func compileSchema(name string, data []byte) *jsonschema.Schema {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		panic(fmt.Sprintf("parse %s: %v", name, err))
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource(name, doc); err != nil {
		panic(fmt.Sprintf("add %s: %v", name, err))
	}
	return c.MustCompile(name)
}

// validateSchema validates value against schema, returning a SchemaError that never includes the offending value.
func validateSchema(schema *jsonschema.Schema, value any) error {
	err := schema.Validate(value)
	if err == nil {
		return nil
	}
	var invalid *jsonschema.ValidationError
	if !errors.As(err, &invalid) {
		return &SchemaError{Message: "could not be validated"}
	}
	// Descend while there is a single cause, stopping at a branch (eg: a failed oneOf), which is where the violation
	// is best described from.
	for len(invalid.Causes) == 1 {
		invalid = invalid.Causes[0]
	}
	return &SchemaError{Pointer: joinPointer(invalid.InstanceLocation), Message: maskedMessage(invalid.ErrorKind)}
}

// maskedMessage describes a violation in terms of what the schema wants, never what the value is.
func maskedMessage(k jsonschema.ErrorKind) string {
	switch k := k.(type) {
	case *kind.Group, *kind.Schema:
		return "value is invalid"
	case *kind.OneOf:
		if len(k.Subschemas) > 1 {
			return "value matches more than one of the allowed shapes"
		}
		return "value does not match any of the allowed shapes"
	case *kind.AnyOf:
		return "value does not match any of the allowed shapes"
	case *kind.Not:
		return "value matches a shape it must not"
	case *kind.FalseSchema:
		return "value is not allowed"
	case *kind.Type:
		return "value must be of type " + strings.Join(k.Want, " or ")
	case *kind.Enum:
		return "value is not one of the allowed values"
	case *kind.Const:
		return "value is not the allowed value"
	case *kind.Format:
		return "value is not a valid " + k.Want
	case *kind.Pattern:
		return "value does not match the pattern " + k.Want
	case *kind.MinLength:
		return fmt.Sprintf("value must be at least %d characters long", k.Want)
	case *kind.MaxLength:
		return fmt.Sprintf("value must be at most %d characters long", k.Want)
	case *kind.Minimum:
		return "value must be at least " + ratString(k.Want)
	case *kind.Maximum:
		return "value must be at most " + ratString(k.Want)
	case *kind.ExclusiveMinimum:
		return "value must be more than " + ratString(k.Want)
	case *kind.ExclusiveMaximum:
		return "value must be less than " + ratString(k.Want)
	case *kind.MultipleOf:
		return "value must be a multiple of " + ratString(k.Want)
	case *kind.MinItems:
		return fmt.Sprintf("array must have at least %d items", k.Want)
	case *kind.MaxItems:
		return fmt.Sprintf("array must have at most %d items", k.Want)
	case *kind.UniqueItems:
		return "array items must be unique"
	case *kind.MinProperties:
		return fmt.Sprintf("object must have at least %d properties", k.Want)
	case *kind.MaxProperties:
		return fmt.Sprintf("object must have at most %d properties", k.Want)
	case *kind.Required, *kind.AdditionalProperties, *kind.DependentRequired, *kind.Dependency:
		// These name properties (keys), never values, so their own messages are safe.
		return k.LocalizedString(printer)
	case *kind.PropertyNames:
		return fmt.Sprintf("property name %q is invalid", k.Property)
	}
	return fmt.Sprintf("value fails the schema's %q keyword", strings.Join(k.KeywordPath(), "/"))
}

func ratString(r *big.Rat) string {
	if r.IsInt() {
		return r.Num().String()
	}
	f, _ := r.Float64()
	return fmt.Sprint(f)
}
