package store

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/zalando/go-keyring"

	"github.com/eswan18/gray/api/internal/auth/idptest"
)

func randomHex(t testing.TB, n int) string {
	t.Helper()
	b := make([]byte, n)
	_, err := rand.Read(b)
	require.NoError(t, err)
	return hex.EncodeToString(b)
}

func TestKeychainValueFitsTheMacOSLimit(t *testing.T) {
	// A realistic sign-in: an access token as identity mints them (ES256,
	// a long username), its 44-character refresh token, and long URLs.
	idp := idptest.New(t)
	idp.Resource = "https://app.graytasks.com/api"
	grant := idp.Grant(idptest.GrantOptions{
		ClientID: "gray-cli",
		Resource: idp.Resource,
		Scope:    "gray:read gray:write",
		Username: strings.Repeat("u", 64),
	})
	require.Len(t, grant.Refresh, 44)
	tok := Tokens{
		Access:    NewSecret(grant.Access),
		Refresh:   NewSecret(grant.Refresh),
		ExpiresAt: time.Date(2026, 12, 1, 10, 30, 0, 123456789, time.UTC),
		Scope:     "gray:read gray:write",
		ClientID:  "gray-cli",
		TokenURL:  "https://identity.some-long-organisation-name.example.com/oauth/token",
	}
	value, err := encodeTokens(tok, "https://"+strings.Repeat("h", 253)+":65535")
	require.NoError(t, err)
	t.Logf("the stored JSON is %d bytes", len(value))
	assert.Less(t, len(value), 3000)
	assert.LessOrEqual(t, len(value), maxKeychainSecret)

	// go-keyring's macOS helper refuses a command over 4,096 bytes, and only
	// after it has started security; SystemKeychain refuses one first. The
	// largest secret it takes fits with any account a server URL can give.
	account := "https://" + strings.Repeat("h", 253) + ":65535"
	assert.LessOrEqual(t, securityCommandLength(KeychainService, account, strings.Repeat("x", maxKeychainSecret)), securityCommandLimit)
	assert.Less(t, securityCommandLength(KeychainService, "https://app.graytasks.com", string(value)), securityCommandLimit)
}

// keyringSource returns the pinned go-keyring's directory in the module
// cache, never downloading it.
func keyringSource(t *testing.T) string {
	t.Helper()
	cmd := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/zalando/go-keyring")
	cmd.Env = append(os.Environ(), "GOPROXY=off", "GOFLAGS=-mod=readonly")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	require.NoError(t, err, "go list: %s (run `go mod download` in api/)", stderr.String())
	dir := strings.TrimSpace(string(out))
	require.NotEmpty(t, dir, "go-keyring is not in the module cache: run `go mod download` in api/")
	return dir
}

func TestKeychainHelperTakesTheSecretOnStdin(t *testing.T) {
	// Design 8.2: a keychain helper is given the secret on its standard
	// input, never in its arguments, where any user of the machine could
	// read it (ps). This pins that to the go-keyring version in go.mod.
	dir := keyringSource(t)
	path := filepath.Join(dir, "keyring_darwin.go")
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, 0)
	require.NoError(t, err)

	consts := map[string]string{}
	ast.Inspect(file, func(n ast.Node) bool {
		if spec, ok := n.(*ast.ValueSpec); ok {
			for i, name := range spec.Names {
				if i < len(spec.Values) {
					if lit, ok := spec.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
						v, err := strconv.Unquote(lit.Value)
						require.NoError(t, err)
						consts[name.Name] = v
					}
				}
			}
		}
		return true
	})
	// The helper is named by its absolute path, never looked up in PATH,
	// where a directory of someone else's could shadow it.
	require.Equal(t, "/usr/bin/security", consts["execPathKeychain"])

	isExecCommand := func(call *ast.CallExpr) bool {
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return false
		}
		x, ok := sel.X.(*ast.Ident)
		return ok && x.Name == "exec" && (sel.Sel.Name == "Command" || sel.Sel.Name == "CommandContext")
	}
	mentions := func(n ast.Node, names ...string) bool {
		found := false
		ast.Inspect(n, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok {
				for _, name := range names {
					if id.Name == name {
						found = true
					}
				}
			}
			return true
		})
		return found
	}

	var commands int
	var set *ast.FuncDecl
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		if fn.Name.Name == "Set" {
			set = fn
		}
		ast.Inspect(fn, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || !isExecCommand(call) {
				return true
			}
			commands++
			pos := fset.Position(call.Pos())
			require.NotEmpty(t, call.Args, pos)
			first, ok := call.Args[0].(*ast.Ident)
			assert.True(t, ok && first.Name == "execPathKeychain", "%s: runs a program other than execPathKeychain", pos)
			for _, arg := range call.Args {
				assert.False(t, mentions(arg, "password", "command"), "%s: a secret in the helper's arguments", pos)
			}
			return true
		})
	}
	assert.Equal(t, 4, commands, "Get, Set, Delete and DeleteAll each run security once")
	require.NotNil(t, set, "keyring_darwin.go has no Set")

	// Set runs `security -i` and writes the add-generic-password command,
	// password and all, to its standard input.
	var interactive, stdinPipe, written bool
	var format string
	ast.Inspect(set, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if isExecCommand(call) && len(call.Args) == 2 {
			if lit, ok := call.Args[1].(*ast.BasicLit); ok && lit.Value == `"-i"` {
				interactive = true
			}
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
			switch {
			case sel.Sel.Name == "StdinPipe":
				stdinPipe = true
			case sel.Sel.Name == "WriteString" && len(call.Args) == 2 && mentions(call.Args[0], "stdIn") && mentions(call.Args[1], "command"):
				written = true
			case sel.Sel.Name == "Sprintf" && len(call.Args) == 4 && mentions(call.Args[3], "password"):
				if lit, ok := call.Args[0].(*ast.BasicLit); ok {
					format, _ = strconv.Unquote(lit.Value)
				}
			}
		}
		return true
	})
	assert.True(t, interactive, "Set runs security -i")
	assert.True(t, stdinPipe, "Set opens the helper's standard input")
	assert.True(t, written, "Set writes the command to the helper's standard input")
	// securityCommandLength measures exactly this line.
	assert.Equal(t, "add-generic-password -U -s %s -a %s -w %s\n", format)
	assert.Equal(t, "go-keyring-base64:", consts["base64EncodingPrefix"])

	// Nothing puts a secret in the helper's environment.
	assert.False(t, mentions(file, "Env", "Setenv"), "keyring_darwin.go sets an environment")
}

func TestSystemKeychainMapsNotFound(t *testing.T) {
	// keyring.MockInit replaces go-keyring's provider for the whole test
	// binary, so no test of the real keychain runs in this process (they
	// run in a child), and this test is not parallel.
	keyring.MockInit()
	kc := systemKeychain{}
	_, err := kc.Get(KeychainService, "https://x.test")
	assert.ErrorIs(t, err, ErrNotInKeychain)

	secret := "s-" + randomHex(t, 8)
	require.NoError(t, kc.Set(KeychainService, "https://x.test", secret))
	got, err := kc.Get(KeychainService, "https://x.test")
	require.NoError(t, err)
	assert.Equal(t, secret, got)

	require.NoError(t, kc.Delete(KeychainService, "https://x.test"))
	assert.NoError(t, kc.Delete(KeychainService, "https://x.test"), "deleting what is absent is no error")
	_, err = kc.Get(KeychainService, "https://x.test")
	assert.ErrorIs(t, err, ErrNotInKeychain)
}

func TestSystemKeychainSaysWhenThereIsNone(t *testing.T) {
	ops := func(kc Keychain) []error {
		_, getErr := kc.Get(KeychainService, "https://x.test")
		return []error{getErr, kc.Set(KeychainService, "https://x.test", "v"), kc.Delete(KeychainService, "https://x.test")}
	}

	// No keychain on this platform, or no security program to run.
	for _, cause := range []error{keyring.ErrUnsupportedPlatform, fmt.Errorf("fork/exec /usr/bin/security: %w", fs.ErrNotExist)} {
		keyring.MockInitWithError(cause)
		for _, err := range ops(systemKeychain{}) {
			assert.ErrorIs(t, err, ErrKeychainUnavailable)
		}
	}

	// A failed probe (no session bus, no Secret Service): go-keyring is
	// never asked, so it cannot start a bus of its own.
	keyring.MockInitWithError(errors.New("go-keyring was called"))
	probe := func() error { return fmt.Errorf("%w: no D-Bus session bus", ErrKeychainUnavailable) }
	for _, err := range ops(systemKeychain{probe: probe}) {
		assert.ErrorIs(t, err, ErrKeychainUnavailable)
		assert.NotContains(t, err.Error(), "go-keyring was called")
	}

	// Anything else is the keychain refusing, which is no reason to use a
	// file instead.
	keyring.MockInitWithError(errors.New("locked"))
	for _, err := range ops(systemKeychain{}) {
		require.Error(t, err)
		assert.NotErrorIs(t, err, ErrKeychainUnavailable)
	}
}

func TestSystemKeychainRefusesOversizedValues(t *testing.T) {
	keyring.MockInit()
	kc := systemKeychain{}
	err := kc.Set(KeychainService, "https://x.test", strings.Repeat("x", maxKeychainSecret+1))
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrKeychainUnavailable)
	assert.Contains(t, err.Error(), "too large")
	_, err = kc.Get(KeychainService, "https://x.test")
	assert.ErrorIs(t, err, ErrNotInKeychain, "nothing was stored")

	err = kc.Set(KeychainService, "https://"+strings.Repeat("h", securityCommandLimit), "v")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "too large")
}

func TestNoKeychain(t *testing.T) {
	var kc Keychain = NoKeychain{}
	_, err := kc.Get(KeychainService, "a")
	assert.ErrorIs(t, err, ErrKeychainUnavailable)
	assert.ErrorIs(t, kc.Set(KeychainService, "a", "v"), ErrKeychainUnavailable)
	assert.ErrorIs(t, kc.Delete(KeychainService, "a"), ErrKeychainUnavailable)
}

// runChild runs one test of this binary in a child process, with env added
// to this process's environment, and returns its output. The child must
// pass: a skip fails the parent.
func runChild(t *testing.T, test string, env ...string) string {
	t.Helper()
	out, err := childOutput(test, env...)
	requireChildPassed(t, test, out, err)
	return out
}

// childOutput runs one test of this binary in a child process and returns
// its output, and its error if it failed.
func childOutput(test string, env ...string) (string, error) {
	cmd := exec.Command(os.Args[0], "-test.run=^"+test+"$", "-test.count=1", "-test.v")
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func requireChildPassed(t *testing.T, test, out string, err error) {
	t.Helper()
	require.NoError(t, err, "%s", out)
	require.Contains(t, out, "--- PASS: "+test, "%s", out)
}

// The tests of this machine's real keychain run only when asked, since they
// write to the user's own keychain (an entry of their own, removed at the
// end): GRAY_TEST_REAL_KEYCHAIN=present expects a working keychain, and
// GRAY_TEST_REAL_KEYCHAIN=absent expects none (a Linux machine with a
// session bus but no Secret Service). GRAY_TEST_REAL_KEYCHAIN_ROUNDS saves
// that many times, for watching the processes it starts.
const (
	envRealKeychain       = "GRAY_TEST_REAL_KEYCHAIN"
	envRealKeychainChild  = "GRAY_TEST_REAL_KEYCHAIN_CHILD"
	envRealKeychainRounds = "GRAY_TEST_REAL_KEYCHAIN_ROUNDS"
)

func TestRealKeychain(t *testing.T) {
	if os.Getenv(envRealKeychain) == "" {
		t.Skipf("set %s=present (or absent) to test this machine's keychain", envRealKeychain)
	}
	// In a child process, where no test has replaced go-keyring's provider
	// with its mock.
	t.Log(runChild(t, "TestRealKeychainChild", envRealKeychainChild+"=1"))
}

func TestRealKeychainChild(t *testing.T) {
	if os.Getenv(envRealKeychainChild) != "1" {
		t.Skip("run by TestRealKeychain")
	}
	expect := os.Getenv(envRealKeychain)
	rounds := 3
	if n, err := strconv.Atoi(os.Getenv(envRealKeychainRounds)); err == nil && n > 0 {
		rounds = n
	}
	account := "https://gray-test-" + randomHex(t, 6) + ".invalid"
	kc := SystemKeychain()
	t.Cleanup(func() {
		if err := kc.Delete(KeychainService, account); err != nil && !errors.Is(err, ErrKeychainUnavailable) {
			t.Errorf("removing the test entry: %v", err)
		}
		if expect != "absent" {
			_, err := kc.Get(KeychainService, account)
			assert.ErrorIs(t, err, ErrNotInKeychain, "the test entry is gone")
		}
	})
	config := t.TempDir()
	dir := filepath.Join(config, "server")
	var notices []string
	s := Open(Options{ConfigDir: config, Dir: dir, Account: account, Keychain: kc, Notice: func(m string) { notices = append(notices, m) }})
	newTokens := func() Tokens {
		return Tokens{
			Access:    NewSecret("acc-" + randomHex(t, 300)),
			Refresh:   NewSecret("ref-" + randomHex(t, 20)),
			ExpiresAt: time.Date(2026, 12, 1, 10, 30, 0, 0, time.UTC),
			Scope:     "gray:read gray:write",
			ClientID:  "gray-cli",
			TokenURL:  "https://id.test/oauth/token",
		}
	}

	switch expect {
	case "absent":
		require.NoError(t, s.Save(newTokens()))
		k, _, err := s.Kind()
		require.NoError(t, err)
		assert.Equal(t, KindFile, k)
		assert.Len(t, notices, 1)
		_, err = kc.Get(KeychainService, account)
		assert.ErrorIs(t, err, ErrKeychainUnavailable)
	default:
		var last Tokens
		for range rounds {
			last = newTokens()
			require.NoError(t, s.Save(last))
		}
		k, _, err := s.Kind()
		require.NoError(t, err)
		assert.Equal(t, KindKeychain, k)
		assert.NoFileExists(t, filepath.Join(dir, "tokens.json"))
		assert.Empty(t, notices)
		got, ok, err := s.Load()
		require.NoError(t, err)
		require.True(t, ok)
		assert.True(t, last.Access.Reveal() == got.Access.Reveal() && last.Refresh.Reveal() == got.Refresh.Reveal(), "the loaded tokens differ")

		raw, err := kc.Get(KeychainService, account)
		require.NoError(t, err)
		var members map[string]any
		require.NoError(t, json.Unmarshal([]byte(raw), &members), "the entry is the record's JSON")
		assert.True(t, members["access_token"] == last.Access.Reveal(), "access_token")
	}

	require.NoError(t, s.Delete())
	_, ok, err := s.Load()
	require.NoError(t, err)
	assert.False(t, ok)
	if expect != "absent" {
		_, err = kc.Get(KeychainService, account)
		assert.ErrorIs(t, err, ErrNotInKeychain)
	}
}
