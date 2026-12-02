package prefs_test

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/prefs"
)

func ptr(s string) *string { return &s }

// env is a LookupEnv over a map: a key in the map is set, even to "".
func env(vars map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := vars[k]
		return v, ok
	}
}

// A layer of the precedence order, highest first.
type layer int

const (
	flagLayer layer = iota
	envLayer
	fileLayer
)

func (l layer) String() string { return [...]string{"flag", "env", "file"}[l] }

// key describes one preference to TestResolvePrecedence: how to set it in each
// layer and how to read the resolved value.
type key struct {
	name   string
	values [][2]string // pairs (winner's value, the others' value)
	set    func(l layer, v string, f *prefs.Flags, vars map[string]string, file *prefs.File)
	got    func(p prefs.Prefs) string
}

func TestResolvePrecedence(t *testing.T) {
	keys := []key{
		{
			name:   "server",
			values: [][2]string{{"https://a.test", "https://b.test"}, {"https://b.test", "https://a.test"}},
			set: func(l layer, v string, f *prefs.Flags, vars map[string]string, file *prefs.File) {
				switch l {
				case flagLayer:
					f.Server = ptr(v)
				case envLayer:
					vars["GRAY_SERVER"] = v
				case fileLayer:
					file.Server = ptr(v)
				}
			},
			got: func(p prefs.Prefs) string { return p.Server.String() },
		},
		{
			// The flag layer of output is --json, which the command tree turns
			// into Flags.Output "json" (or "text" for --json=false).
			name:   "output",
			values: [][2]string{{"json", "text"}, {"text", "json"}},
			set: func(l layer, v string, f *prefs.Flags, vars map[string]string, file *prefs.File) {
				switch l {
				case flagLayer:
					f.Output = ptr(v)
				case envLayer:
					vars["GRAY_OUTPUT"] = v
				case fileLayer:
					file.Output = v
				}
			},
			got: func(p prefs.Prefs) string {
				if p.JSON {
					return "json"
				}
				return "text"
			},
		},
		{
			name:   "color",
			values: [][2]string{{"always", "never"}, {"never", "always"}, {"auto", "never"}},
			set: func(l layer, v string, f *prefs.Flags, vars map[string]string, file *prefs.File) {
				switch l {
				case flagLayer:
					f.Color = ptr(v)
				case envLayer:
					vars["GRAY_COLOR"] = v
				case fileLayer:
					file.Color = v
				}
			},
			got: func(p prefs.Prefs) string { return p.Color },
		},
	}
	// Every non-empty subset of the three layers: each alone, every pair, and
	// all three. The highest layer present wins.
	subsets := [][]layer{
		{flagLayer}, {envLayer}, {fileLayer},
		{flagLayer, envLayer}, {flagLayer, fileLayer}, {envLayer, fileLayer},
		{flagLayer, envLayer, fileLayer},
	}
	for _, k := range keys {
		for _, s := range subsets {
			for _, pair := range k.values {
				winner := s[0]
				name := k.name + "/"
				for i, l := range s {
					if i > 0 {
						name += "+"
					}
					name += l.String()
				}
				name += "/" + pair[0]
				t.Run(name, func(t *testing.T) {
					var f prefs.Flags
					vars := map[string]string{}
					var file prefs.File
					for _, l := range s {
						v := pair[1]
						if l == winner {
							v = pair[0]
						}
						k.set(l, v, &f, vars, &file)
					}
					p, err := prefs.Resolve(f, env(vars), file)
					require.NoError(t, err)
					assert.Equal(t, pair[0], k.got(p), "the %s layer should win", winner)
					if k.name == "color" {
						assert.Equal(t, winner == flagLayer, p.ColorFromFlag)
					}
				})
			}
		}
	}

	t.Run("defaults", func(t *testing.T) {
		p, err := prefs.Resolve(prefs.Flags{}, env(nil), prefs.File{})
		require.NoError(t, err)
		require.NotNil(t, p.Server)
		assert.Equal(t, "https://app.graytasks.com", p.Server.String())
		assert.Equal(t, prefs.DefaultServer, p.Server.String())
		assert.Empty(t, p.ServerEmptiedBy)
		assert.False(t, p.JSON)
		assert.Equal(t, "auto", p.Color)
		assert.False(t, p.ColorFromFlag)
	})

	t.Run("a nil LookupEnv is an empty environment", func(t *testing.T) {
		p, err := prefs.Resolve(prefs.Flags{}, nil, prefs.File{})
		require.NoError(t, err)
		assert.Equal(t, prefs.DefaultServer, p.Server.String())
	})
}

func TestServerCanBeExplicitlyEmptied(t *testing.T) {
	file := prefs.File{Server: ptr("https://file.test")}
	tests := []struct {
		name      string
		flags     prefs.Flags
		vars      map[string]string
		file      prefs.File
		want      string // "" for no server
		emptiedBy string
	}{
		{
			name:      `--server ""`,
			flags:     prefs.Flags{Server: ptr("")},
			vars:      map[string]string{"GRAY_SERVER": "https://env.test"},
			file:      file,
			emptiedBy: "--server",
		},
		{
			name:      "GRAY_SERVER set to the empty string",
			vars:      map[string]string{"GRAY_SERVER": ""},
			file:      file,
			emptiedBy: "GRAY_SERVER",
		},
		{
			name:      `server = "" in config.toml`,
			file:      prefs.File{Server: ptr("")},
			emptiedBy: "config.toml",
		},
		{
			name: "GRAY_SERVER unset gives the file's value",
			file: file,
			want: "https://file.test",
		},
		{
			name: "GRAY_SERVER unset and no file give the default",
			want: "https://app.graytasks.com",
		},
		{
			// Set-but-empty and unset differ only for GRAY_SERVER.
			name: "GRAY_OUTPUT and GRAY_COLOR set to the empty string count as unset",
			vars: map[string]string{"GRAY_OUTPUT": "", "GRAY_COLOR": ""},
			want: "https://app.graytasks.com",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := prefs.Resolve(tt.flags, env(tt.vars), tt.file)
			require.NoError(t, err)
			if tt.want == "" {
				assert.Nil(t, p.Server)
				assert.Equal(t, tt.emptiedBy, p.ServerEmptiedBy)
				return
			}
			require.NotNil(t, p.Server)
			assert.Equal(t, tt.want, p.Server.String())
			assert.Empty(t, p.ServerEmptiedBy)
		})
	}

	t.Run("GRAY_OUTPUT and GRAY_COLOR set to the empty string fall through to the file", func(t *testing.T) {
		p, err := prefs.Resolve(prefs.Flags{}, env(map[string]string{"GRAY_OUTPUT": "", "GRAY_COLOR": ""}),
			prefs.File{Output: "json", Color: "never"})
		require.NoError(t, err)
		assert.True(t, p.JSON)
		assert.Equal(t, "never", p.Color)
	})

	t.Run(`config set server "" removes the key, so the default applies again`, func(t *testing.T) {
		f := prefs.File{Server: ptr("https://file.test")}
		require.NoError(t, f.Set("server", ""))
		assert.Nil(t, f.Server)
		p, err := prefs.Resolve(prefs.Flags{}, env(nil), f)
		require.NoError(t, err)
		assert.Equal(t, prefs.DefaultServer, p.Server.String())
	})
}

func TestResolveNamesTheBadLayer(t *testing.T) {
	tests := []struct {
		name  string
		flags prefs.Flags
		vars  map[string]string
		file  prefs.File
		layer string
	}{
		{name: "GRAY_SERVER", vars: map[string]string{"GRAY_SERVER": "http://example.com"}, layer: "GRAY_SERVER"},
		{name: "server in the file", file: prefs.File{Server: ptr("http://example.com")}, layer: "config.toml"},
		{name: "GRAY_COLOR", vars: map[string]string{"GRAY_COLOR": "purple"}, layer: "GRAY_COLOR"},
		{name: "GRAY_OUTPUT", vars: map[string]string{"GRAY_OUTPUT": "yaml"}, layer: "GRAY_OUTPUT"},
		{name: "output in the file", file: prefs.File{Output: "yaml"}, layer: "config.toml"},
		{name: "color in the file", file: prefs.File{Color: "purple"}, layer: "config.toml"},
		{name: "--server", flags: prefs.Flags{Server: ptr("http://example.com")}, layer: "--server"},
		{name: "--color", flags: prefs.Flags{Color: ptr("purple")}, layer: "--color"},
		{name: `--color ""`, flags: prefs.Flags{Color: ptr("")}, layer: "--color"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := prefs.Resolve(tt.flags, env(tt.vars), tt.file)
			require.Error(t, err)
			assert.True(t, strings.HasPrefix(err.Error(), tt.layer+": "), "%q should begin with the layer %s", err, tt.layer)
			var le *prefs.LayerError
			require.True(t, errors.As(err, &le), "%T should be a *prefs.LayerError", err)
			assert.Equal(t, tt.layer, le.Layer)
			assert.Equal(t, strings.HasPrefix(tt.layer, "--"), le.FromFlag())
		})
	}

	t.Run("a bad value in a layer that does not win is not consulted", func(t *testing.T) {
		p, err := prefs.Resolve(prefs.Flags{Color: ptr("never")},
			env(map[string]string{"GRAY_SERVER": "https://env.test", "GRAY_COLOR": "purple"}),
			prefs.File{Server: ptr("http://example.com"), Color: "purple"})
		require.NoError(t, err)
		assert.Equal(t, "https://env.test", p.Server.String())
		assert.Equal(t, "never", p.Color)
	})

	t.Run("the error never shows a password in the URL", func(t *testing.T) {
		_, err := prefs.Resolve(prefs.Flags{}, env(map[string]string{"GRAY_SERVER": "https://user:hunter2@x.test"}), prefs.File{})
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "hunter2")
	})
}

func TestConfigFileRoundTrip(t *testing.T) {
	t.Run("set, save and load give the same file", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "gray")
		var f prefs.File
		require.NoError(t, f.Set("server", "https://x.test"))
		require.NoError(t, f.Set("output", "json"))
		require.NoError(t, f.Set("color", "never"))
		require.NoError(t, f.Save(dir))

		got, err := prefs.LoadFile(dir)
		require.NoError(t, err)
		assert.Equal(t, f, got)
		require.NotNil(t, got.Server)
		assert.Equal(t, "https://x.test", *got.Server)

		// Save replaces the file through a temporary one, which it leaves nowhere.
		entries, err := os.ReadDir(dir)
		require.NoError(t, err)
		require.Len(t, entries, 1)
		assert.Equal(t, "config.toml", entries[0].Name())

		if runtime.GOOS == "darwin" || runtime.GOOS == "linux" {
			fi, err := os.Stat(filepath.Join(dir, "config.toml"))
			require.NoError(t, err)
			assert.Equal(t, os.FileMode(0o600), fi.Mode().Perm(), "config.toml's mode")
			di, err := os.Stat(dir)
			require.NoError(t, err)
			assert.Equal(t, os.FileMode(0o700), di.Mode().Perm(), "the directory's mode")
		}
	})

	t.Run(`a hand-written server = "" survives a save`, func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "config.toml"), []byte("server = \"\"\n"), 0o600))
		f, err := prefs.LoadFile(dir)
		require.NoError(t, err)
		require.NotNil(t, f.Server)
		assert.Empty(t, *f.Server)

		require.NoError(t, f.Set("color", "never"))
		require.NoError(t, f.Save(dir))
		got, err := prefs.LoadFile(dir)
		require.NoError(t, err)
		require.NotNil(t, got.Server, "the explicit empty server must not be lost")
		assert.Empty(t, *got.Server)
		assert.Equal(t, "never", got.Color)
	})

	t.Run("an emptied file saves and loads as the zero file", func(t *testing.T) {
		dir := t.TempDir()
		f := prefs.File{Server: ptr("https://x.test")}
		require.NoError(t, f.Set("server", ""))
		require.NoError(t, f.Save(dir))
		got, err := prefs.LoadFile(dir)
		require.NoError(t, err)
		assert.Equal(t, prefs.File{}, got)
	})

	t.Run("no file is the zero file", func(t *testing.T) {
		got, err := prefs.LoadFile(filepath.Join(t.TempDir(), "missing"))
		require.NoError(t, err)
		assert.Equal(t, prefs.File{}, got)
	})

	bad := []struct {
		name    string
		content string
		want    []string // each must appear in the error, beside the path
	}{
		{name: "an unknown key", content: "server = \"https://x.test\"\nbogus = 1\n", want: []string{"bogus"}},
		{name: "an unknown table", content: "[extra]\nkey = 1\n", want: []string{"extra"}},
		{name: "malformed TOML", content: "server = \n"},
		{name: "a value of the wrong type", content: "server = 3\n"},
	}
	for _, tt := range bad {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "config.toml")
			require.NoError(t, os.WriteFile(path, []byte(tt.content), 0o600))
			_, err := prefs.LoadFile(dir)
			require.Error(t, err)
			assert.Contains(t, err.Error(), path)
			for _, w := range tt.want {
				assert.Contains(t, err.Error(), w)
			}
		})
	}

	t.Run("an empty configuration directory is refused, never the working directory", func(t *testing.T) {
		_, err := prefs.LoadFile("")
		require.Error(t, err)
		require.Error(t, prefs.File{}.Save(""))
	})
}

func TestSetValidates(t *testing.T) {
	tests := []struct {
		key, value string
		ok         bool
		want       string // the stored value, when ok
	}{
		{key: "server", value: "https://x.test", ok: true, want: "https://x.test"},
		{key: "server", value: "https://App.X.test:443/", ok: true, want: "https://app.x.test"},
		{key: "server", value: "http://localhost:3000", ok: true, want: "http://localhost:3000"},
		{key: "server", value: "http://example.com"},
		{key: "server", value: "app.graytasks.com"},
		{key: "output", value: "text", ok: true, want: "text"},
		{key: "output", value: "json", ok: true, want: "json"},
		{key: "output", value: "yaml"},
		{key: "output", value: "JSON"},
		{key: "color", value: "auto", ok: true, want: "auto"},
		{key: "color", value: "always", ok: true, want: "always"},
		{key: "color", value: "never", ok: true, want: "never"},
		{key: "color", value: "purple"},
		{key: "bogus", value: "x"},
		{key: "bogus", value: ""},
	}
	for _, tt := range tests {
		t.Run(tt.key+"="+tt.value, func(t *testing.T) {
			var f prefs.File
			err := f.Set(tt.key, tt.value)
			if !tt.ok {
				require.Error(t, err)
				assert.Equal(t, prefs.File{}, f, "a refused value changes nothing")
				return
			}
			require.NoError(t, err)
			got, err := f.Get(tt.key)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}

	t.Run(`"" removes each key`, func(t *testing.T) {
		f := prefs.File{Server: ptr("https://x.test"), Output: "json", Color: "never"}
		for _, k := range prefs.Keys {
			require.NoError(t, f.Set(k, ""))
		}
		assert.Equal(t, prefs.File{}, f)
	})

	t.Run("an unknown key names the keys", func(t *testing.T) {
		var f prefs.File
		err := f.Set("bogus", "x")
		require.Error(t, err)
		assert.Contains(t, err.Error(), `"bogus"`)
		for _, k := range prefs.Keys {
			assert.Contains(t, err.Error(), k)
		}
		_, err = f.Get("bogus")
		require.Error(t, err)
	})

	t.Run("the keys", func(t *testing.T) {
		assert.Equal(t, []string{"server", "output", "color"}, prefs.Keys)
	})
}
