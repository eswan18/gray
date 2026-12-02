// Package prefs holds gray's local preferences: the config.toml file, the
// precedence of flag, environment, file and default, the rules for a server's
// URL, where each server's local state lives, and the machine's time zone
// name.
//
// Nothing here is secret: tokens are never written to config.toml.
package prefs

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
)

// DefaultServer is the server gray talks to unless a layer overrides it (the
// owner's decision).
const DefaultServer = "https://app.graytasks.com"

// Keys are config.toml's keys, in the order gray shows them.
var Keys = []string{"server", "output", "color"}

// FileName is the configuration file's name in the configuration directory.
const FileName = "config.toml"

// The environment variables that override config.toml.
const (
	EnvServer = "GRAY_SERVER"
	EnvOutput = "GRAY_OUTPUT"
	EnvColor  = "GRAY_COLOR"
)

// The layers a value can come from, as errors and the "no server" message
// name them.
const (
	layerServerFlag = "--server"
	layerJSONFlag   = "--json"
	layerColorFlag  = "--color"
	layerFile       = FileName
)

// File is config.toml: this machine's preferences.
type File struct {
	Server *string `toml:"server,omitempty"` // nil: absent; "" written by hand: explicitly no server
	Output string  `toml:"output,omitempty"` // "text" or "json"
	Color  string  `toml:"color,omitempty"`  // "auto", "always" or "never"
}

// LoadFile reads config.toml from configDir. With no file it returns the zero
// File. A key it does not know, malformed TOML and a value of the wrong type
// are errors naming the file's path. It does not check the values: Resolve
// does, naming the file, so that `gray config set` can still fix a bad one.
func LoadFile(configDir string) (File, error) {
	if configDir == "" {
		return File{}, errors.New("no configuration directory is set")
	}
	path := filepath.Join(configDir, FileName)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return File{}, nil
	}
	if err != nil {
		return File{}, fmt.Errorf("reading %s: %w", path, err)
	}
	var f File
	md, err := toml.Decode(string(data), &f)
	if err != nil {
		return File{}, fmt.Errorf("%s: %w", path, err)
	}
	if undecoded := md.Undecoded(); len(undecoded) > 0 {
		keys := make([]string, len(undecoded))
		for i, k := range undecoded {
			keys[i] = fmt.Sprintf("%q", k.String())
		}
		return File{}, fmt.Errorf("%s: unknown key %s; the keys are %s", path, strings.Join(keys, ", "), keyList())
	}
	return f, nil
}

// Save writes f to config.toml in configDir, creating the directory (mode
// 0700) if needed. It writes a temporary file (mode 0600) in the directory
// and renames it over config.toml, so a reader sees the old file or the new
// one, never part of one.
func (f File) Save(configDir string) error {
	if configDir == "" {
		return errors.New("no configuration directory is set")
	}
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(f); err != nil {
		return fmt.Errorf("encoding %s: %w", FileName, err)
	}
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		return fmt.Errorf("creating %s: %w", configDir, err)
	}
	path := filepath.Join(configDir, FileName)
	tmp, err := os.CreateTemp(configDir, "."+FileName+".*")
	if err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := writeAndClose(tmp, buf.Bytes()); err != nil {
		return errors.Join(fmt.Errorf("writing %s: %w", path, err), removeTemp(tmp.Name()))
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return errors.Join(fmt.Errorf("replacing %s: %w", path, err), removeTemp(tmp.Name()))
	}
	return nil
}

func writeAndClose(f *os.File, data []byte) error {
	_, werr := f.Write(data)
	serr := f.Sync()
	cerr := f.Close()
	return errors.Join(werr, serr, cerr)
}

func removeTemp(name string) error {
	if err := os.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("removing the temporary file %s: %w", name, err)
	}
	return nil
}

// Get returns the value the file gives key, or "" when it gives none.
func (f File) Get(key string) (string, error) {
	switch key {
	case "server":
		if f.Server == nil {
			return "", nil
		}
		return *f.Server, nil
	case "output":
		return f.Output, nil
	case "color":
		return f.Color, nil
	}
	return "", unknownKey(key)
}

// Set sets key to value after checking the value, storing a server in its
// normalized form. An empty value removes the key, so that the default
// applies again. A refused value leaves f unchanged.
func (f *File) Set(key, value string) error {
	switch key {
	case "server":
		if value == "" {
			f.Server = nil
			return nil
		}
		u, err := ParseServer(value)
		if err != nil {
			return fmt.Errorf("server: %w", err)
		}
		s := u.String()
		f.Server = &s
		return nil
	case "output":
		if value != "" {
			if err := checkOutput(value); err != nil {
				return err
			}
		}
		f.Output = value
		return nil
	case "color":
		if value != "" {
			if err := checkColor(value); err != nil {
				return err
			}
		}
		f.Color = value
		return nil
	}
	return unknownKey(key)
}

func unknownKey(key string) error {
	return fmt.Errorf("unknown key %q; the keys are %s", key, keyList())
}

func keyList() string {
	return strings.Join(Keys[:len(Keys)-1], ", ") + " and " + Keys[len(Keys)-1]
}

func checkOutput(v string) error {
	if v == "text" || v == "json" {
		return nil
	}
	return fmt.Errorf(`output must be "text" or "json", not %q`, v)
}

func checkColor(v string) error {
	if v == "auto" || v == "always" || v == "never" {
		return nil
	}
	return fmt.Errorf(`color must be "auto", "always" or "never", not %q`, v)
}

// Flags are the command line's preferences: nil when the flag was not given.
// `--server ""` is a pointer to "". Output is "json" for --json and "text"
// for --json=false.
type Flags struct{ Server, Output, Color *string }

// Prefs are the preferences in effect.
type Prefs struct {
	Server *url.URL // DefaultServer unless overridden; nil only when a layer explicitly empties it
	// ServerEmptiedBy names the layer that emptied the server ("--server",
	// "GRAY_SERVER" or "config.toml") when Server is nil, and is "" otherwise.
	ServerEmptiedBy string
	JSON            bool
	Color           string // "auto", "always" or "never"
	ColorFromFlag   bool   // --color was given; only then may "always" override NO_COLOR
}

// A LayerError is a bad value, and the layer that gave it.
type LayerError struct {
	Layer string // "--server", "--json", "--color", "GRAY_SERVER", "GRAY_OUTPUT", "GRAY_COLOR" or "config.toml"
	Err   error
}

func (e *LayerError) Error() string { return e.Layer + ": " + e.Err.Error() }
func (e *LayerError) Unwrap() error { return e.Err }

// FromFlag reports whether the bad value came from a flag, which makes it a
// usage error.
func (e *LayerError) FromFlag() bool { return strings.HasPrefix(e.Layer, "-") }

// Resolve applies flag, then environment (GRAY_SERVER, GRAY_OUTPUT,
// GRAY_COLOR), then file, then default, per key: the first layer present
// gives the key its value, and lower layers are not consulted. A layer that
// is present wins even when empty: that is how a server is explicitly
// emptied. An empty GRAY_OUTPUT or GRAY_COLOR counts as unset. A bad value is
// a *LayerError naming its layer ("GRAY_SERVER: ..."). A nil lookupEnv is an
// empty environment.
func Resolve(flags Flags, lookupEnv func(string) (string, bool), file File) (Prefs, error) {
	if lookupEnv == nil {
		lookupEnv = func(string) (string, bool) { return "", false }
	}
	var p Prefs

	raw, layer := DefaultServer, ""
	if flags.Server != nil {
		raw, layer = *flags.Server, layerServerFlag
	} else if v, ok := lookupEnv(EnvServer); ok {
		raw, layer = v, EnvServer
	} else if file.Server != nil {
		raw, layer = *file.Server, layerFile
	}
	if raw == "" {
		p.ServerEmptiedBy = layer
	} else {
		u, err := ParseServer(raw)
		if err != nil {
			if layer == "" {
				layer = "the default server"
			}
			return Prefs{}, &LayerError{Layer: layer, Err: err}
		}
		p.Server = u
	}

	output, layer := "text", ""
	if flags.Output != nil {
		output, layer = *flags.Output, layerJSONFlag
	} else if v, ok := lookupEnv(EnvOutput); ok && v != "" {
		output, layer = v, EnvOutput
	} else if file.Output != "" {
		output, layer = file.Output, layerFile
	}
	if err := checkOutput(output); err != nil {
		return Prefs{}, &LayerError{Layer: layer, Err: err}
	}
	p.JSON = output == "json"

	p.Color, layer = "auto", ""
	if flags.Color != nil {
		p.Color, layer = *flags.Color, layerColorFlag
		p.ColorFromFlag = true
	} else if v, ok := lookupEnv(EnvColor); ok && v != "" {
		p.Color, layer = v, EnvColor
	} else if file.Color != "" {
		p.Color, layer = file.Color, layerFile
	}
	if err := checkColor(p.Color); err != nil {
		return Prefs{}, &LayerError{Layer: layer, Err: err}
	}
	return p, nil
}
