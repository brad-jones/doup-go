package src

import (
	"bytes"
	_ "embed"
	"encoding/json/v2"
	"fmt"
	"io"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

type DoupConfigFile interface {
	schema() *jsonschema.Schema
}

func FromJson[T DoupConfigFile](r io.Reader) (*T, error) {
	var result T

	data, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("read: %w", err)
	}

	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("parse: %w", err)
	}

	if err := result.schema().Validate(doc); err != nil {
		return nil, fmt.Errorf("validate: %w", err)
	}

	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}

	return &result, nil
}
