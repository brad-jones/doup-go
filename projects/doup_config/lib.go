package doupconfig

import (
	"io"

	"github.com/brad-jones/doup-go/projects/doup_config/src"
)

type (
	DoupConfigFile     = src.DoupConfigFile
	DoupBotConfigFile  = src.DoupBotConfigFile
	DoupRepoConfigFile = src.DoupRepoConfigFile
)

// FromJson validates a JSON document against the schema of T & decodes it into a new T.
func FromJson[T DoupConfigFile](r io.Reader) (*T, error) {
	return src.FromJson[T](r)
}
