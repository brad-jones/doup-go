package src

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// View is which view of a config a value belongs to, see Loaded.
type View int

const (
	// ViewLiteral is exactly as written, `${env:...}` references and all. Can be saved without leaking secrets.
	ViewLiteral View = iota

	// ViewResolved has env overrides merged, `${env:...}` references resolved & config wide defaults (eg: the repo
	// config's top-level `with`) applied. The view to read config from.
	ViewResolved
)

// ConfigFile is the type set of doup's config files, which all load, validate & save the same way.
type ConfigFile interface {
	DoupBotConfigFile | DoupRepoConfigFile
}

// fileKind describes a type of config file.
type fileKind struct {
	// names are the file names LocateFile searches for, earlier names win within a dir.
	names []string

	// envPrefix: env vars named `<envPrefix>_<PATH>` override the file, eg: `DOUP_BOT_CONCURRENCY__REPOS=8`.
	envPrefix string

	// stopAtGitRoot: LocateFile searches no higher than the first dir containing `.git` (a repo's root), so it never
	// picks up a config from outside the repo.
	stopAtGitRoot bool

	// secretRefs: the config's values may hold `${secret:...}` references, which the env vars they resolve to may not.
	secretRefs bool

	schema *jsonschema.Schema
}

// configFile is implemented by the pointer of every ConfigFile type.
type configFile interface {
	kind() *fileKind
	setSource(path string)

	// hydrate runs after every successful schema validation & decode, for work the schema can't express (eg: reading
	// a referenced file). baseDir is the dir of the config file the values came from, if any, for resolving relative
	// paths. In ViewLiteral values may still hold `${env:...}` references, so those should be left alone.
	hydrate(baseDir string, view View) error

	// applyDefaults runs on ViewResolved only, after hydrate, to fill values in from config wide defaults.
	applyDefaults()
}

// ConfigFilePtr is the pointer of a ConfigFile type. It's never written out: as the second type parameter of the
// generic functions it's inferred, eg: `Load[DoupBotConfigFile]()`.
type ConfigFilePtr[T ConfigFile] interface {
	*T
	configFile
}

func kindOf[T ConfigFile, PT ConfigFilePtr[T]]() *fileKind {
	var zero T
	return PT(&zero).kind()
}

// Loaded is the result of Load: two copies, or views, of a config.
type Loaded[T ConfigFile] struct {
	// File is exactly what is in the file (ViewLiteral), env overrides excluded. Keeps its source so Save works. Nil
	// when no config file was found.
	File *T

	// Merged is the file with env overrides applied (ViewResolved). Has no source, so it can never be saved.
	Merged *T
}

// LocateFile walks up from startDir (default: the current dir) looking for the type's file names, returning the
// first match or "" when there is none. The nearest dir wins & earlier names win within a dir. The repo config
// searches no higher than the repo's root (the first dir containing `.git`).
func LocateFile[T ConfigFile, PT ConfigFilePtr[T]](startDir string) (string, error) {
	k := kindOf[T, PT]()
	if startDir == "" {
		var err error
		if startDir, err = os.Getwd(); err != nil {
			return "", fmt.Errorf("determine the current directory: %w", err)
		}
	}
	dir, err := filepath.Abs(startDir)
	if err != nil {
		return "", fmt.Errorf("determine the absolute path of %q: %w", startDir, err)
	}
	for {
		for _, name := range k.names {
			candidate := filepath.Join(dir, name)
			if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
				return candidate, nil
			}
		}
		// Exists rather than is a dir, as `.git` is a file in a linked worktree.
		if _, err := os.Stat(filepath.Join(dir, ".git")); k.stopAtGitRoot && err == nil {
			return "", nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", nil
		}
		dir = parent
	}
}

// Load locates a config file, see LocateFile, & applies env overrides over it, see the README. With no file, the
// merged result is built from the env alone. Either way it must satisfy the schema as a whole.
func Load[T ConfigFile, PT ConfigFilePtr[T]](opts ...Option) (*Loaded[T], error) {
	o := newOptions(opts)
	env, err := layeredEnvValue(o.environ(), kindOf[T, PT]().envPrefix, o.scope)
	if err != nil {
		return nil, err
	}
	return load[T, PT](o, env)
}

func load[T ConfigFile, PT ConfigFilePtr[T]](o options, env any) (*Loaded[T], error) {
	path, err := LocateFile[T, PT](o.startDir)
	if err != nil {
		return nil, err
	}

	var file *T
	merged, baseDir := any(map[string]any{}), ""
	if path != "" {
		if file, err = FromFile[T, PT](path); err != nil {
			return nil, err
		}
		if merged, err = toValue(file); err != nil {
			return nil, err
		}
		// Relative paths in the merged view (from the file or the env) resolve against the file's dir.
		baseDir = filepath.Dir(path)
	}

	resolvedConfig, err := resolved[T, PT](mergeValues(merged, env), baseDir, o.vars())
	if err != nil {
		return nil, err
	}
	return &Loaded[T]{File: file, Merged: resolvedConfig}, nil
}

// FromFile reads a JSON or YAML config file, chosen by its extension, giving the ViewLiteral view. Parse, validation &
// hydration failures are wrapped in a FileError.
func FromFile[T ConfigFile, PT ConfigFilePtr[T]](path string) (*T, error) {
	var parse func([]byte) (any, error)
	switch filepath.Ext(path) {
	case ".json":
		parse = parseJSON
	case ".yaml", ".yml":
		parse = parseYAML
	default:
		return nil, &UnsupportedExtensionError{Path: path}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config file %q: %w", path, err)
	}
	value, err := parse(data)
	var config *T
	if err == nil {
		config, err = validated[T, PT](value, filepath.Dir(path))
	}
	if err != nil {
		return nil, &FileError{Path: path, Err: err}
	}
	PT(config).setSource(path)
	return config, nil
}

// FromJSON parses, validates & hydrates a JSON config, giving the ViewLiteral view. Relative paths in it resolve
// against the current dir.
func FromJSON[T ConfigFile, PT ConfigFilePtr[T]](data []byte) (*T, error) {
	value, err := parseJSON(data)
	if err != nil {
		return nil, err
	}
	return validated[T, PT](value, "")
}

// FromYAML parses, validates & hydrates a YAML config, giving the ViewLiteral view. Relative paths in it resolve
// against the current dir.
func FromYAML[T ConfigFile, PT ConfigFilePtr[T]](data []byte) (*T, error) {
	value, err := parseYAML(data)
	if err != nil {
		return nil, err
	}
	return validated[T, PT](value, "")
}

// FromEnv builds a config from env vars alone, giving the ViewResolved view. Takes the same options as Load, other
// than WithStartDir.
func FromEnv[T ConfigFile, PT ConfigFilePtr[T]](opts ...Option) (*T, error) {
	o := newOptions(opts)
	env, err := layeredEnvValue(o.environ(), kindOf[T, PT]().envPrefix, o.scope)
	if err != nil {
		return nil, err
	}
	return resolved[T, PT](env, "", o.vars())
}

// validated builds the ViewLiteral view of value: `${env:...}` references are checked but kept as written, and no
// config wide defaults are applied.
func validated[T ConfigFile, PT ConfigFilePtr[T]](value any, baseDir string) (*T, error) {
	if err := checkRefs(value); err != nil {
		return nil, err
	}
	return decode[T, PT](value, baseDir, ViewLiteral)
}

// resolved builds the ViewResolved view of value: its `${env:...}` references are resolved, then it's validated,
// decoded & hydrated, before config wide defaults are applied.
func resolved[T ConfigFile, PT ConfigFilePtr[T]](value any, baseDir string, v vars) (*T, error) {
	value, err := resolveRefs(value, v, kindOf[T, PT]().secretRefs)
	if err != nil {
		return nil, err
	}
	config, err := decode[T, PT](value, baseDir, ViewResolved)
	if err != nil {
		return nil, err
	}
	PT(config).applyDefaults()
	return config, nil
}

// decodeOptions accept strings for numbers & bools, as env vars are always strings. The schemas only allow the
// strings that parse.
var decodeOptions = json.WithUnmarshalers(json.JoinUnmarshalers(
	json.UnmarshalFromFunc(unmarshalBool),
	json.UnmarshalFromFunc(unmarshalNumber[int]),
	json.UnmarshalFromFunc(unmarshalNumber[uint64]),
))

func unmarshalNumber[N int | uint64](dec *jsontext.Decoder, out *N) error {
	token, err := dec.ReadToken()
	if err != nil {
		return err
	}
	var text string
	switch token.Kind() {
	case '0':
		text = token.String()
	case '"':
		if text = token.String(); !isDigits(text) {
			return errors.New("not a number")
		}
	default:
		return errors.New("not a number")
	}
	var zero N
	if _, signed := any(zero).(int); signed {
		n, err := strconv.ParseInt(text, 10, 0)
		*out = N(n)
		return err
	}
	n, err := strconv.ParseUint(text, 10, 64)
	*out = N(n)
	return err
}

func unmarshalBool(dec *jsontext.Decoder, out *bool) error {
	token, err := dec.ReadToken()
	if err != nil {
		return err
	}
	switch token.Kind() {
	case 't', 'f':
		*out = token.Bool()
		return nil
	case '"':
		switch token.String() {
		case "true":
			*out = true
			return nil
		case "false":
			*out = false
			return nil
		}
	}
	return errors.New("not true or false")
}

func decode[T ConfigFile, PT ConfigFilePtr[T]](value any, baseDir string, view View) (*T, error) {
	if err := validateSchema(kindOf[T, PT]().schema, value); err != nil {
		return nil, err
	}
	data, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("serialize config as JSON: %w", err)
	}
	config := new(T)
	if err := json.Unmarshal(data, config, decodeOptions); err != nil {
		return nil, fmt.Errorf("config matched its schema but could not be decoded: %w", err)
	}
	if err := PT(config).hydrate(baseDir, view); err != nil {
		return nil, err
	}
	return config, nil
}

// Serialized deterministically, with 2 space indents.
func toJSON(config any) ([]byte, error) {
	data, err := json.Marshal(config, json.Deterministic(true), jsontext.WithIndent("  "))
	if err != nil {
		return nil, fmt.Errorf("serialize config as JSON: %w", err)
	}
	return append(data, '\n'), nil
}

func toYAML(config any) ([]byte, error) {
	data, err := toJSON(config)
	if err != nil {
		return nil, err
	}
	out, err := jsonToYAML(data)
	if err != nil {
		return nil, fmt.Errorf("serialize config as YAML: %w", err)
	}
	return out, nil
}

func toFile(config any, path string) error {
	var data []byte
	var err error
	switch filepath.Ext(path) {
	case ".json":
		data, err = toJSON(config)
	case ".yaml", ".yml":
		data, err = toYAML(config)
	default:
		return &UnsupportedExtensionError{Path: path}
	}
	if err != nil {
		return err
	}
	return writeFile(path, data)
}

// save writes config back to path, editing a YAML file in place to keep its comments, see patchYAML.
func save(config any, path string) error {
	if path == "" {
		return ErrNoSource
	}
	if ext := filepath.Ext(path); ext == ".yaml" || ext == ".yml" {
		if original, err := os.ReadFile(path); err == nil {
			data, err := toYAML(config)
			if err != nil {
				return err
			}
			if patched, ok := patchYAML(original, data); ok {
				data = patched
			}
			return writeFile(path, data)
		}
	}
	return toFile(config, path)
}

func writeFile(path string, data []byte) error {
	mode := fs.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	if err := os.WriteFile(path, data, mode); err != nil {
		return fmt.Errorf("write config file %q: %w", path, err)
	}
	return nil
}

// Option configures Load, FromEnv & LoadBotOrDefault.
type Option func(*options)

type options struct {
	startDir string
	scope    string
	allow    func(name string) bool
	env      environ
	envSet   bool
}

func newOptions(opts []Option) options {
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	return o
}

func (o options) environ() environ {
	if o.envSet {
		return o.env
	}
	return processEnviron()
}

func (o options) vars() vars {
	lookup := os.LookupEnv
	if o.envSet {
		lookup = o.env.lookup
	}
	return vars{lookup: lookup, allow: o.allow}
}

// WithStartDir sets where Load starts looking for the config file, the current dir by default.
func WithStartDir(dir string) Option {
	return func(o *options) { o.startDir = dir }
}

// WithEnvScope layers env vars starting with `<scope>_` over those of the type's prefix, eg: `DOUP_REPO_0` so that
// `DOUP_REPO_0_PLATFORM__USE` beats `DOUP_REPO_PLATFORM__USE`. See RepoEnvPrefix.
func WithEnvScope(scope string) Option {
	return func(o *options) { o.scope = strings.TrimRight(scope, "_") }
}

// WithEnvAllow limits the env vars that `${env:...}` references may name to those allow returns true for. Use it
// when the config is less trusted than the process, eg: a repo's config, written by anyone who can commit to it,
// shouldn't be able to read every secret the bot has (see RepoEnv.Allows).
//
// A reference to a var that is not allowed is never read: it is treated as unset when it has a default
// (`${env:NAME:-default}`), otherwise it fails with an EnvVarNotAllowedError.
func WithEnvAllow(allow func(name string) bool) Option {
	return func(o *options) { o.allow = allow }
}

// WithEnviron uses env (`KEY=VALUE` pairs, as from os.Environ) instead of the process environment, both for env
// overrides & for resolving `${env:...}` references. Mostly for tests.
func WithEnviron(env []string) Option {
	return func(o *options) { o.env, o.envSet = env, true }
}
