//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// install.sh, the repository's install script, run as people run it, by
// each of sh, dash and bash --posix that this machine has, against a local
// server laid out as the release's host is, on a PATH that holds only the
// programs the script may use (and a uname that says what each test needs).
// Without one of those shells, wget, shasum or shellcheck the tests that
// need it skip, unless GRAY_REQUIRE_INSTALL_TOOLS is 1, as in CI's CLI job,
// where they fail instead. They install nothing outside their temporary
// directories and reach no host but the loopback.

// missingTool skips the test, or fails it when tools are required.
func missingTool(t *testing.T, format string, args ...any) {
	t.Helper()
	if os.Getenv(requireInstallTools) == "1" {
		t.Fatalf("%s is 1, and "+format, append([]any{requireInstallTools}, args...)...)
	}
	t.Skipf(format, args...)
}

// installScript is install.sh's absolute path.
func installScript(t *testing.T) string {
	t.Helper()
	p, err := filepath.Abs(filepath.Join("..", "..", "..", "install.sh"))
	require.NoError(t, err)
	return p
}

// installShell is a shell install.sh must run under, by its command line.
type installShell struct {
	name string
	argv []string
}

// installShells are sh, dash and bash --posix, each that this machine has.
func installShells(t *testing.T) []installShell {
	t.Helper()
	var out []installShell
	for _, s := range []struct {
		name  string
		flags []string
	}{{"sh", nil}, {"dash", nil}, {"bash", []string{"--posix"}}} {
		p, err := exec.LookPath(s.name)
		if err != nil {
			if os.Getenv(requireInstallTools) == "1" {
				t.Fatalf("%s is 1, and %s is not installed", requireInstallTools, s.name)
			}
			t.Logf("%s is not installed here: the install script's tests run without it", s.name)
			continue
		}
		out = append(out, installShell{name: strings.Join(append([]string{s.name}, s.flags...), " "), argv: append([]string{p}, s.flags...)})
	}
	if len(out) == 0 {
		missingTool(t, "none of sh, dash and bash is installed")
	}
	return out
}

// eachShell runs f as a subtest for each shell.
func eachShell(t *testing.T, f func(t *testing.T, sh installShell)) {
	for _, sh := range installShells(t) {
		t.Run(sh.name, func(t *testing.T) {
			t.Parallel()
			f(t, sh)
		})
	}
}

// releaseHost serves releases as GitHub lays them out under
// <base>/download/<tag>/<file>, with <base>/latest/download/<file>
// redirected to the latest release's, and records every path asked for.
type releaseHost struct {
	srv *httptest.Server

	mu       sync.Mutex
	releases map[string]map[string][]byte // tag -> file name -> contents
	latest   string
	asked    []string
}

// hostile is a 404's body: escape sequences install.sh must never relay.
const hostile = "\x1b]0;owned\x07\x1b[2J\x1b[31mnot found\n"

func newReleaseHost(t *testing.T) *releaseHost {
	t.Helper()
	h := &releaseHost{releases: map[string]map[string][]byte{}}
	h.srv = httptest.NewServer(http.HandlerFunc(h.serve))
	t.Cleanup(h.srv.Close)
	return h
}

func (h *releaseHost) serve(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.asked = append(h.asked, r.URL.Path)
	_, rest, ok := strings.Cut(r.URL.Path, "/releases/")
	if !ok {
		http.Error(w, hostile, http.StatusNotFound)
		return
	}
	if name, ok := strings.CutPrefix(rest, "latest/download/"); ok && h.latest != "" {
		prefix, _, _ := strings.Cut(r.URL.Path, "/releases/")
		http.Redirect(w, r, prefix+"/releases/download/"+h.latest+"/"+name, http.StatusFound)
		return
	}
	if tagFile, ok := strings.CutPrefix(rest, "download/"); ok {
		tag, name, _ := strings.Cut(tagFile, "/")
		if data, ok := h.releases[tag][name]; ok {
			_, _ = w.Write(data)
			return
		}
	}
	http.Error(w, hostile, http.StatusNotFound)
}

// base is the address install.sh is given for the host's releases.
func (h *releaseHost) base() string {
	return h.srv.URL + "/releases"
}

// requests are the paths asked for so far.
func (h *releaseHost) requests() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.asked)
}

// publish adds a release of files, with their checksums.txt as sha256sum
// writes it unless files has one already, and makes it the latest unless
// its tag has a prerelease part.
func (h *releaseHost) publish(tag string, files map[string][]byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	files = maps.Clone(files)
	if _, ok := files["checksums.txt"]; !ok {
		files["checksums.txt"] = checksums(files)
	}
	h.releases[tag] = files
	if !strings.Contains(tag, "-") {
		h.latest = tag
	}
}

// withdraw removes a release's file.
func (h *releaseHost) withdraw(tag, name string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.releases[tag], name)
}

// checksums is files' checksums.txt, as sha256sum writes it.
func checksums(files map[string][]byte) []byte {
	var names []string
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	var b bytes.Buffer
	for _, name := range names {
		sum := sha256.Sum256(files[name])
		fmt.Fprintf(&b, "%s  %s\n", hex.EncodeToString(sum[:]), name)
	}
	return b.Bytes()
}

// fakeGray is a stand-in for gray that prints a version line, as gray
// version prints it, for a tag and a platform.
func fakeGray(tag, goos, goarch string) []byte {
	return []byte(fmt.Sprintf("#!/bin/sh\n[ \"$1\" = version ] || exit 2\necho 'gray %s (fake) go0 %s/%s'\n", tag, goos, goarch))
}

// fullRelease is a release of a fake gray for every one of the Makefile's
// platforms.
func fullRelease(t *testing.T, tag string) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	for _, asset := range cliAssets(t) {
		parts := strings.Split(asset, "-")
		files[asset] = fakeGray(tag, parts[1], parts[2])
	}
	return files
}

// sandbox is one run's world: its HOME, its TMPDIR, and a directory of the
// programs on its PATH.
type sandbox struct {
	home, tmp, bin string
	path           string // PATH; bin unless a test adds to it
	uname          [2]string
	env            map[string]string
}

// scriptTools are the programs install.sh may run, besides uname and the
// shell's own built-ins. grep is wget's alone.
var scriptTools = []string{"awk", "chmod", "curl", "grep", "mkdir", "mktemp", "mv", "rm", "sha256sum", "shasum", "wget"}

// newSandbox is a sandbox whose uname says it is os on arch, with every
// tool of scriptTools this machine has but those left out.
func newSandbox(t *testing.T, os_, arch string, without ...string) *sandbox {
	t.Helper()
	root := t.TempDir()
	sb := &sandbox{
		home:  filepath.Join(root, "home"),
		tmp:   filepath.Join(root, "tmp"),
		bin:   filepath.Join(root, "path"),
		uname: [2]string{os_, arch},
		env:   map[string]string{},
	}
	for _, d := range []string{sb.home, sb.tmp, sb.bin} {
		require.NoError(t, os.Mkdir(d, 0o700))
	}
	sb.path = sb.bin
	for _, tool := range scriptTools {
		if slices.Contains(without, tool) {
			continue
		}
		if p, err := exec.LookPath(tool); err == nil {
			require.NoError(t, os.Symlink(p, filepath.Join(sb.bin, tool)))
		}
	}
	require.NoError(t, os.Symlink(fakeUname(t), filepath.Join(sb.bin, "uname")))
	return sb
}

// fakeUname is the path of the stand-in for uname, testdata/uname, which
// answers from FAKE_UNAME_S and FAKE_UNAME_M. It is a file of the
// repository, linked into each sandbox, and never one a test writes: these
// tests run at once, and a program started by one, between its fork and its
// exec, holds every file another has open, a script being written among
// them. Linux refuses to run a file anything holds open for writing ("Text
// file busy", exit 126), so a script a test wrote and ran at once failed
// now and then. Nothing else these tests write is run: the fake gray
// reaches the script through curl or wget, which write it themselves.
func fakeUname(t *testing.T) string {
	t.Helper()
	p, err := filepath.Abs(filepath.Join("testdata", "uname"))
	require.NoError(t, err)
	info, err := os.Stat(p)
	require.NoError(t, err)
	require.NotZero(t, info.Mode().Perm()&0o111, "%s is not executable: git lost its mode", p)
	return p
}

// installDir is where install.sh installs by default: ~/.local/bin.
func (sb *sandbox) installDir() string {
	return filepath.Join(sb.home, ".local", "bin")
}

// result is what a run of install.sh did.
type result struct {
	code           int
	stdout, stderr string
}

// run runs install.sh under sh in sb, its environment sb's alone, with the
// script as a file, or, if stdin is not nil, read from stdin, as curl | sh
// gives it.
func (sb *sandbox) run(t *testing.T, sh installShell, stdin []byte) result {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	args := slices.Clone(sh.argv[1:])
	if stdin == nil {
		args = append(args, installScript(t))
	}
	cmd := exec.CommandContext(ctx, sh.argv[0], args...)
	cmd.Dir = sb.home
	cmd.Env = []string{"PATH=" + sb.path, "HOME=" + sb.home, "TMPDIR=" + sb.tmp,
		"FAKE_UNAME_S=" + sb.uname[0], "FAKE_UNAME_M=" + sb.uname[1]}
	for k, v := range sb.env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	require.NoError(t, ctx.Err(), "install.sh under %s did not finish in time", sh.name)
	code := 0
	if err != nil {
		var exit *exec.ExitError
		require.ErrorAs(t, err, &exit, "running install.sh under %s", sh.name)
		code = exit.ExitCode()
	}
	return result{code, stdout.String(), stderr.String()}
}

// noLeftovers: the run left no temporary file, in TMPDIR or beside gray.
func (sb *sandbox) noLeftovers(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(sb.tmp)
	require.NoError(t, err)
	assert.Empty(t, entries, "install.sh left files in TMPDIR")
	entries, err = os.ReadDir(dir)
	if os.IsNotExist(err) {
		return
	}
	require.NoError(t, err)
	for _, e := range entries {
		assert.Equal(t, "gray", e.Name(), "install.sh left %s beside gray", e.Name())
	}
}

// noControl: what install.sh printed holds no control character but
// newlines, so nothing it relayed could drive the terminal.
func noControl(t *testing.T, r result) {
	t.Helper()
	for _, s := range []string{r.stdout, r.stderr} {
		for _, c := range s {
			if c != '\n' && (c < 0x20 || c == 0x7f || (c >= 0x80 && c < 0xa0)) {
				t.Errorf("install.sh printed the control character %U: %q", c, s)
				return
			}
		}
	}
}

// platforms are uname's answers install.sh understands, and the release's
// file each installs.
var platforms = []struct{ os, arch, asset string }{
	{"Darwin", "arm64", "gray-darwin-arm64"},
	{"Darwin", "x86_64", "gray-darwin-amd64"},
	{"Linux", "x86_64", "gray-linux-amd64"},
	{"Linux", "amd64", "gray-linux-amd64"},
	{"Linux", "aarch64", "gray-linux-arm64"},
	{"Linux", "arm64", "gray-linux-arm64"},
}

// A good install of the latest release on each platform: the right binary,
// verified, in ~/.local/bin, executable, and nothing else left behind;
// what install.sh asks for are exactly the release's names.
func TestInstallScriptInstallsEachPlatform(t *testing.T) {
	asked := map[string]bool{}
	var mu sync.Mutex
	t.Run("platforms", func(t *testing.T) {
		eachShell(t, func(t *testing.T, sh installShell) {
			for _, p := range platforms {
				t.Run(p.os+"/"+p.arch, func(t *testing.T) {
					host := newReleaseHost(t)
					host.publish("v1.3.0", fullRelease(t, "v1.3.0"))
					release := fullRelease(t, "v1.4.0")
					host.publish("v1.4.0", release)
					sb := newSandbox(t, p.os, p.arch)
					sb.env["GRAY_RELEASES_URL"] = host.base()

					r := sb.run(t, sh, nil)
					require.Equal(t, 0, r.code, "stdout: %s\nstderr: %s", r.stdout, r.stderr)
					assert.Empty(t, r.stderr)
					dest := filepath.Join(sb.installDir(), "gray")
					got, err := os.ReadFile(dest)
					require.NoError(t, err)
					assert.Equal(t, string(release[p.asset]), string(got))
					info, err := os.Stat(dest)
					require.NoError(t, err)
					assert.Equal(t, os.FileMode(0o755), info.Mode().Perm())
					sb.noLeftovers(t, sb.installDir())

					parts := strings.Split(p.asset, "-")
					assert.Equal(t, "Installed gray in "+dest+":\n"+
						"  gray v1.4.0 (fake) go0 "+parts[1]+"/"+parts[2]+"\n"+
						"Note: "+sb.installDir()+" is not on your PATH. Add it in your shell's profile:\n"+
						"  export PATH=\""+sb.installDir()+":$PATH\"\n"+
						"Next, sign in: "+dest+" login\n", r.stdout)
					assert.Equal(t, []string{
						"/releases/latest/download/checksums.txt", "/releases/download/v1.4.0/checksums.txt",
						"/releases/latest/download/" + p.asset, "/releases/download/v1.4.0/" + p.asset,
					}, host.requests())
					mu.Lock()
					asked[p.asset] = true
					mu.Unlock()
				})
			}
		})
	})
	if t.Failed() || t.Skipped() {
		return
	}
	var names []string
	for name := range asked {
		names = append(names, name)
	}
	assert.ElementsMatch(t, cliAssets(t), names, "install.sh asks for other binaries than the Makefile's cli-all builds")
	assert.ElementsMatch(t, releaseAssets(t), names, "install.sh asks for other binaries than release.yml publishes")
}

// GRAY_VERSION installs that release, a prerelease too, and asks for nothing
// of the latest.
func TestInstallScriptInstallsANamedVersion(t *testing.T) {
	eachShell(t, func(t *testing.T, sh installShell) {
		for _, tag := range []string{"v1.3.0", "v1.5.0-rc.1"} {
			t.Run(tag, func(t *testing.T) {
				host := newReleaseHost(t)
				older := fullRelease(t, "v1.3.0")
				host.publish("v1.3.0", older)
				host.publish("v1.4.0", fullRelease(t, "v1.4.0"))
				host.publish("v1.5.0-rc.1", fullRelease(t, "v1.5.0-rc.1"))
				sb := newSandbox(t, "Linux", "x86_64")
				sb.env["GRAY_RELEASES_URL"] = host.base()
				sb.env["GRAY_VERSION"] = tag

				r := sb.run(t, sh, nil)
				require.Equal(t, 0, r.code, "stdout: %s\nstderr: %s", r.stdout, r.stderr)
				got, err := os.ReadFile(filepath.Join(sb.installDir(), "gray"))
				require.NoError(t, err)
				assert.Equal(t, string(fakeGray(tag, "linux", "amd64")), string(got))
				assert.Contains(t, r.stdout, "  gray "+tag+" (fake)")
				assert.Equal(t, []string{"/releases/download/" + tag + "/checksums.txt",
					"/releases/download/" + tag + "/gray-linux-amd64"}, host.requests())
			})
		}
	})
}

// An existing gray is replaced by a rename, never written in place: a link
// to the old file still holds the old program, as a gray that was running
// keeps running it. GRAY_INSTALL_DIR is where it goes, created if missing,
// and on PATH no note is printed.
func TestInstallScriptReplacesGrayInPlace(t *testing.T) {
	eachShell(t, func(t *testing.T, sh installShell) {
		host := newReleaseHost(t)
		release := fullRelease(t, "v2.0.0")
		host.publish("v2.0.0", release)
		sb := newSandbox(t, "Darwin", "arm64")
		dir := filepath.Join(sb.home, "tools", "bin")
		sb.env["GRAY_RELEASES_URL"] = host.base()
		sb.env["GRAY_INSTALL_DIR"] = dir + "/"
		sb.path = sb.bin + ":" + dir

		r := sb.run(t, sh, nil)
		require.Equal(t, 0, r.code, "stdout: %s\nstderr: %s", r.stdout, r.stderr)
		dest := filepath.Join(dir, "gray")
		assert.Equal(t, "Installed gray in "+dest+":\n  gray v2.0.0 (fake) go0 darwin/arm64\nNext, sign in: gray login\n", r.stdout)
		assert.NoDirExists(t, sb.installDir())

		old := []byte("#!/bin/sh\necho 'gray v1.0.0 (old) go0 darwin/arm64'\n")
		require.NoError(t, os.WriteFile(dest, old, 0o755))
		link := filepath.Join(sb.home, "old-gray")
		require.NoError(t, os.Link(dest, link))

		r = sb.run(t, sh, nil)
		require.Equal(t, 0, r.code, "stdout: %s\nstderr: %s", r.stdout, r.stderr)
		got, err := os.ReadFile(dest)
		require.NoError(t, err)
		assert.Equal(t, string(release["gray-darwin-arm64"]), string(got))
		kept, err := os.ReadFile(link)
		require.NoError(t, err)
		assert.Equal(t, string(old), string(kept), "the old gray was written over in place")
		sb.noLeftovers(t, dir)
	})
}

// Another gray earlier on PATH is named, since it is the one that runs.
func TestInstallScriptNamesAnEarlierGray(t *testing.T) {
	eachShell(t, func(t *testing.T, sh installShell) {
		host := newReleaseHost(t)
		host.publish("v2.0.0", fullRelease(t, "v2.0.0"))
		sb := newSandbox(t, "Linux", "aarch64")
		sb.env["GRAY_RELEASES_URL"] = host.base()
		earlier := filepath.Join(sb.home, "earlier")
		require.NoError(t, os.Mkdir(earlier, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(earlier, "gray"), []byte("#!/bin/sh\n"), 0o755))
		sb.path = sb.bin + ":" + earlier + ":" + sb.installDir()

		r := sb.run(t, sh, nil)
		require.Equal(t, 0, r.code, "stdout: %s\nstderr: %s", r.stdout, r.stderr)
		dest := filepath.Join(sb.installDir(), "gray")
		assert.Contains(t, r.stdout, "Note: "+filepath.Join(earlier, "gray")+" comes before it on your PATH")
		assert.Contains(t, r.stdout, "Next, sign in: "+dest+" login\n")
	})
}

// The script read from stdin, as curl | sh runs it, works as the file does,
// and over every loopback form of address.
func TestInstallScriptFromStdin(t *testing.T) {
	script, err := os.ReadFile(installScript(t))
	require.NoError(t, err)
	eachShell(t, func(t *testing.T, sh installShell) {
		host := newReleaseHost(t)
		host.publish("v2.0.0", fullRelease(t, "v2.0.0"))
		_, port, err := net.SplitHostPort(host.srv.Listener.Addr().String())
		require.NoError(t, err)
		for _, base := range []string{host.base(), "http://localhost:" + port + "/releases/"} {
			sb := newSandbox(t, "Linux", "x86_64")
			sb.env["GRAY_RELEASES_URL"] = base
			r := sb.run(t, sh, script)
			require.Equal(t, 0, r.code, "%s\nstdout: %s\nstderr: %s", base, r.stdout, r.stderr)
			assert.FileExists(t, filepath.Join(sb.installDir(), "gray"))
		}
	})
}

// A run that must stop does so with one line on stderr, exit status 1,
// nothing installed, an existing gray untouched and nothing left behind;
// what it prints never relays a server's or a program's bytes.
func TestInstallScriptRefuses(t *testing.T) {
	type setup struct {
		host *releaseHost
		sb   *sandbox
	}
	wrongSum := func(s setup) {
		files := fullRelease(t, "v1.0.0")
		sums := checksums(files)
		files["gray-darwin-arm64"] = []byte("#!/bin/sh\necho changed\n")
		files["checksums.txt"] = sums
		s.host.publish("v1.0.0", files)
	}
	withoutLine := func(s setup) {
		files := fullRelease(t, "v1.0.0")
		others := maps.Clone(files)
		delete(others, "gray-darwin-arm64")
		files["checksums.txt"] = checksums(others)
		s.host.publish("v1.0.0", files)
	}
	twoLines := func(s setup) {
		files := fullRelease(t, "v1.0.0")
		files["checksums.txt"] = append(checksums(files), []byte(strings.Repeat("0", 64)+"  gray-darwin-arm64\n")...)
		s.host.publish("v1.0.0", files)
	}
	withoutSums := func(s setup) {
		s.host.publish("v1.0.0", fullRelease(t, "v1.0.0"))
		s.host.withdraw("v1.0.0", "checksums.txt")
	}
	withoutBinary := func(s setup) {
		files := fullRelease(t, "v1.0.0")
		sums := checksums(files)
		delete(files, "gray-darwin-arm64")
		files["checksums.txt"] = sums
		s.host.publish("v1.0.0", files)
	}
	binary := func(program string) func(setup) {
		return func(s setup) {
			files := fullRelease(t, "v1.0.0")
			files["gray-darwin-arm64"] = []byte(program)
			s.host.publish("v1.0.0", files)
		}
	}
	good := func(s setup) { s.host.publish("v1.0.0", fullRelease(t, "v1.0.0")) }
	env := func(k, v string) func(setup) {
		return func(s setup) {
			good(s)
			s.sb.env[k] = v
		}
	}
	uname := func(os_, arch string) func(setup) {
		return func(s setup) {
			good(s)
			s.sb.uname = [2]string{os_, arch}
		}
	}

	cases := []struct {
		name    string
		setup   func(setup)
		without []string
		says    string
		// asks is whether a request reaches the host before the refusal.
		asks bool
	}{
		{"checksum mismatch", wrongSum, nil, "gray-darwin-arm64 does not match its SHA-256 in the release's checksums.txt", true},
		{"no line in checksums.txt", withoutLine, nil, "the release's checksums.txt has no line for gray-darwin-arm64", true},
		{"two lines in checksums.txt", twoLines, nil, "the release's checksums.txt has no single SHA-256 for gray-darwin-arm64", true},
		{"no checksums.txt", withoutSums, nil, "/checksums.txt failed: the server answered HTTP 404", true},
		{"no binary", withoutBinary, nil, "/gray-darwin-arm64 failed: the server answered HTTP 404", true},
		{"no release", func(setup) {}, nil, "/latest/download/checksums.txt failed: the server answered HTTP 404", true},
		{"a named release that does not exist", env("GRAY_VERSION", "v9.9.9"), nil, "/download/v9.9.9/checksums.txt failed: the server answered HTTP 404", true},
		{"a binary that does not run", binary("#!/bin/sh\nexit 3\n"), nil, "the downloaded gray does not run on this machine", true},
		{"a binary that prints escapes", binary("#!/bin/sh\nprintf 'gray v1.0.0 \\033]0;owned\\007\\n'\n"), nil, "the downloaded gray printed no version it could show", true},
		{"a binary that prints no version", binary("#!/bin/sh\necho hello\n"), nil, "the downloaded gray printed no version it could show", true},
		{"a binary of another version", func(s setup) {
			good(s)
			s.sb.env["GRAY_VERSION"] = "v1.1.0"
			s.host.publish("v1.1.0", fullRelease(t, "v1.0.0"))
		}, nil, "the downloaded gray is not v1.1.0", true},
		{"FreeBSD", uname("FreeBSD", "amd64"), nil, "gray is built for macOS and Linux, each on arm64 (aarch64) or x86_64 (amd64); this is FreeBSD on amd64", false},
		{"Windows", uname("MINGW64_NT-10.0-26100", "x86_64"), nil, "this is MINGW64_NT-10.0-26100 on x86_64", false},
		{"32-bit", uname("Linux", "i686"), nil, "this is Linux on i686", false},
		{"riscv64", uname("Linux", "riscv64"), nil, "this is Linux on riscv64", false},
		{"armv7l", uname("Linux", "armv7l"), nil, "this is Linux on armv7l", false},
		{"a uname that prints escapes", uname("\x1b[2JLinux", "\x1b]0;x\x07"), nil, "this is an unrecognised system on an unrecognised machine", false},
		{"no curl or wget", good, []string{"curl", "wget"}, "neither curl nor wget is installed", false},
		{"no sha256sum or shasum", good, []string{"sha256sum", "shasum"}, "neither sha256sum nor shasum is installed", false},
		{"a relative GRAY_INSTALL_DIR", env("GRAY_INSTALL_DIR", "bin"), nil, "must be an absolute path (GRAY_INSTALL_DIR)", false},
		{"a GRAY_INSTALL_DIR with escapes", env("GRAY_INSTALL_DIR", "/tmp/\x1b[2J"), nil, "has characters this script will not print", false},
		{"no HOME", env("HOME", ""), nil, "HOME is not set", false},
	}
	for _, base := range []string{"http://example.com/releases", "http://127.0.0.1.example.com/releases",
		"http://localhost.example.com/releases", "http://10.0.0.1/releases", "http://[::2]/releases",
		"ftp://127.0.0.1/releases", "file:///tmp/releases", "127.0.0.1/releases", "https://", "https://example.com/a b",
		"https://example.com/releases?x=1", "https://user@example.com/releases", "https://example.com/\x1b[2J"} {
		cases = append(cases, struct {
			name    string
			setup   func(setup)
			without []string
			says    string
			asks    bool
		}{"the base " + fmt.Sprintf("%q", base), env("GRAY_RELEASES_URL", base), nil, "GRAY_RELEASES_URL ", false})
	}
	for _, tag := range []string{"1.2.3", "v1.2", "v1.2.3.4", "v01.2.3", "v1.2.3-", "v1.2.3+build", "v1.2.3-rc 1",
		"v1.2.3/../../x", "latest", "v1.2.3-\x1b[2J"} {
		cases = append(cases, struct {
			name    string
			setup   func(setup)
			without []string
			says    string
			asks    bool
		}{"GRAY_VERSION " + fmt.Sprintf("%q", tag), env("GRAY_VERSION", tag), nil, "GRAY_VERSION must be a release's tag", false})
	}

	eachShell(t, func(t *testing.T, sh installShell) {
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				host := newReleaseHost(t)
				sb := newSandbox(t, "Darwin", "arm64", c.without...)
				sb.env["GRAY_RELEASES_URL"] = host.base()
				c.setup(setup{host, sb})
				dir := sb.installDir()
				if d := sb.env["GRAY_INSTALL_DIR"]; strings.HasPrefix(d, "/") && !strings.Contains(d, "\x1b") {
					dir = d
				}
				// An existing gray, which must survive.
				old := []byte("#!/bin/sh\necho 'gray v0.1.0 (old) go0 darwin/arm64'\n")
				require.NoError(t, os.MkdirAll(dir, 0o755))
				require.NoError(t, os.WriteFile(filepath.Join(dir, "gray"), old, 0o755))

				r := sb.run(t, sh, nil)
				assert.Equal(t, 1, r.code, "stdout: %s\nstderr: %s", r.stdout, r.stderr)
				assert.Empty(t, r.stdout)
				assert.Equal(t, 1, strings.Count(r.stderr, "\n"), "one line: %q", r.stderr)
				assert.True(t, strings.HasPrefix(r.stderr, "install.sh: "), "%q", r.stderr)
				assert.Contains(t, r.stderr, c.says)
				noControl(t, r)
				got, err := os.ReadFile(filepath.Join(dir, "gray"))
				require.NoError(t, err)
				assert.Equal(t, string(old), string(got), "the existing gray was changed")
				sb.noLeftovers(t, dir)
				if c.asks {
					assert.NotEmpty(t, host.requests())
				} else {
					assert.Empty(t, host.requests(), "install.sh asked for files before refusing")
				}
			})
		}
	})
}

// A directory install.sh cannot write, or a directory where gray should be,
// stops it before any download.
func TestInstallScriptRefusesAnUnusableDirectory(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes any directory")
	}
	eachShell(t, func(t *testing.T, sh installShell) {
		for _, c := range []struct {
			name, says string
			prepare    func(dir string)
		}{
			{"read-only", "is not writable by you", func(dir string) {
				require.NoError(t, os.MkdirAll(dir, 0o755))
				require.NoError(t, os.Chmod(dir, 0o555))
				t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
			}},
			{"under a file", "could not create", func(dir string) {
				require.NoError(t, os.MkdirAll(filepath.Dir(dir), 0o755))
				require.NoError(t, os.WriteFile(dir, nil, 0o644))
			}},
			{"gray is a directory", "/gray is a directory", func(dir string) {
				require.NoError(t, os.MkdirAll(filepath.Join(dir, "gray"), 0o755))
			}},
		} {
			t.Run(c.name, func(t *testing.T) {
				host := newReleaseHost(t)
				host.publish("v1.0.0", fullRelease(t, "v1.0.0"))
				sb := newSandbox(t, "Linux", "x86_64")
				sb.env["GRAY_RELEASES_URL"] = host.base()
				c.prepare(sb.installDir())
				r := sb.run(t, sh, nil)
				assert.Equal(t, 1, r.code, "stdout: %s\nstderr: %s", r.stdout, r.stderr)
				assert.Contains(t, r.stderr, c.says)
				assert.Empty(t, host.requests())
				entries, err := os.ReadDir(sb.tmp)
				require.NoError(t, err)
				assert.Empty(t, entries)
			})
		}
	})
}

// GRAY_VERSION is checked as release.yml checks a tag (its TAG_PATTERN):
// install.sh accepts exactly the tags the workflow publishes.
func TestInstallScriptAcceptsTheWorkflowsTags(t *testing.T) {
	pattern := releaseTagPattern(t)
	tags := []string{"v0.0.0", "v0.1.0", "v1.2.3", "v10.20.30", "v1.2.3-rc.1", "v1.2.3-alpha-2", "v1.2.3-0", "v1.2.3-RC.1",
		"v1.2.3-a..b", "1.2.3", "v1.2", "v1.2.3.4", "v01.2.3", "v1.02.3", "v1.2.03", "v1.2.3-", "v1.2.3+build",
		"v1.2.3-rc_1", "v1.2.3-rc/1", "V1.2.3", "vv1.2.3", "v1.2.3 ", " v1.2.3", "v-1.2.3", "v1.-2.3", "v.1.2.3",
		"v1..2.3", "v", "v1.2.3-ü"}
	eachShell(t, func(t *testing.T, sh installShell) {
		host := newReleaseHost(t)
		for _, tag := range tags {
			sb := newSandbox(t, "Linux", "x86_64")
			sb.env["GRAY_RELEASES_URL"] = host.base()
			sb.env["GRAY_VERSION"] = tag
			r := sb.run(t, sh, nil)
			require.Equal(t, 1, r.code, "%q: there is no release, so no run can succeed", tag)
			refused := strings.Contains(r.stderr, "GRAY_VERSION must be")
			assert.Equal(t, !pattern.MatchString(tag), refused, "%q: install.sh refused it %v: %s", tag, refused, r.stderr)
		}
	})
}

// Without curl, wget downloads, over the same addresses.
func TestInstallScriptFallsBackToWget(t *testing.T) {
	if _, err := exec.LookPath("wget"); err != nil {
		missingTool(t, "wget is not installed here")
	}
	eachShell(t, func(t *testing.T, sh installShell) {
		host := newReleaseHost(t)
		host.publish("v2.0.0", fullRelease(t, "v2.0.0"))
		sb := newSandbox(t, "Linux", "arm64", "curl")
		sb.env["GRAY_RELEASES_URL"] = host.base()
		r := sb.run(t, sh, nil)
		require.Equal(t, 0, r.code, "stdout: %s\nstderr: %s", r.stdout, r.stderr)
		assert.Contains(t, r.stdout, "  gray v2.0.0 (fake) go0 linux/arm64\n")
		sb.noLeftovers(t, sb.installDir())

		sb = newSandbox(t, "Linux", "arm64", "curl")
		sb.env["GRAY_RELEASES_URL"] = host.base()
		sb.env["GRAY_VERSION"] = "v3.0.0"
		r = sb.run(t, sh, nil)
		assert.Equal(t, 1, r.code)
		assert.Contains(t, r.stderr, "/download/v3.0.0/checksums.txt failed (wget could not fetch it)")
		noControl(t, r)
	})
}

// Without sha256sum, shasum verifies, and refuses a mismatch as well.
func TestInstallScriptFallsBackToShasum(t *testing.T) {
	if _, err := exec.LookPath("shasum"); err != nil {
		missingTool(t, "shasum is not installed here")
	}
	eachShell(t, func(t *testing.T, sh installShell) {
		host := newReleaseHost(t)
		host.publish("v2.0.0", fullRelease(t, "v2.0.0"))
		sb := newSandbox(t, "Darwin", "x86_64", "sha256sum")
		sb.env["GRAY_RELEASES_URL"] = host.base()
		r := sb.run(t, sh, nil)
		require.Equal(t, 0, r.code, "stdout: %s\nstderr: %s", r.stdout, r.stderr)

		files := fullRelease(t, "v2.1.0")
		files["checksums.txt"] = checksums(fullRelease(t, "v2.0.0"))
		host.publish("v2.1.0", files)
		r = sb.run(t, sh, nil)
		assert.Equal(t, 1, r.code)
		assert.Contains(t, r.stderr, "does not match its SHA-256")
	})
}

// A script cut off anywhere before its last line, as a dropped download
// gives it to sh, runs nothing: it asks for nothing and writes nothing.
func TestInstallScriptCutShortRunsNothing(t *testing.T) {
	script, err := os.ReadFile(installScript(t))
	require.NoError(t, err)
	last := bytes.LastIndex(script, []byte("\nmain \"$@\"\n"))
	require.Positive(t, last, "install.sh does not end by calling main")
	require.Equal(t, len(script), last+len("\nmain \"$@\"\n"), "install.sh has something after its call of main")
	// Every line's end before the call, and every line's middle.
	var cuts []int
	start := 0
	for i := 0; i <= last; i++ {
		if script[i] == '\n' {
			cuts = append(cuts, start+(i-start)/2, i, i+1)
			start = i + 1
		}
	}
	slices.Sort(cuts)
	cuts = slices.Compact(cuts)
	eachShell(t, func(t *testing.T, sh installShell) {
		host := newReleaseHost(t)
		host.publish("v2.0.0", fullRelease(t, "v2.0.0"))
		sb := newSandbox(t, "Darwin", "arm64")
		sb.env["GRAY_RELEASES_URL"] = host.base()
		// The whole script does install, so the cut ones are seen to stop.
		require.Equal(t, 0, sb.run(t, sh, script).code)
		require.NotEmpty(t, host.requests())

		// Each cut in a HOME and TMPDIR of its own, several at once; the
		// address names the cut, so a request shows which one asked.
		var wg sync.WaitGroup
		var mu sync.Mutex
		var problems []string
		sem := make(chan struct{}, runtime.GOMAXPROCS(0))
		root := t.TempDir()
		for _, cut := range cuts {
			wg.Add(1)
			sem <- struct{}{}
			go func() {
				defer wg.Done()
				defer func() { <-sem }()
				if problem := runCut(sh, sb, root, host.srv.URL, script, cut); problem != "" {
					mu.Lock()
					problems = append(problems, problem)
					mu.Unlock()
				}
			}()
		}
		wg.Wait()
		sort.Strings(problems)
		if len(problems) > 0 {
			t.Errorf("%d of %d cuts did something; the first: %q", len(problems), len(cuts), problems[:min(len(problems), 5)])
		}
		for _, p := range host.requests() {
			if strings.Contains(p, "/cut") {
				t.Errorf("install.sh cut short asked for %s", p)
			}
		}
	})
}

// runCut runs script cut at byte cut under sh, with sb's programs, in a
// HOME and TMPDIR of its own under root, and says what it should not have
// done, if anything: run on a goroutine of its own, it fails no test itself.
func runCut(sh installShell, sb *sandbox, root, url string, script []byte, cut int) string {
	dir, err := os.MkdirTemp(root, "cut")
	if err != nil {
		return err.Error()
	}
	home, tmp := filepath.Join(dir, "home"), filepath.Join(dir, "tmp")
	for _, d := range []string{home, tmp} {
		if err := os.Mkdir(d, 0o700); err != nil {
			return err.Error()
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, sh.argv[0], sh.argv[1:]...)
	cmd.Dir = home
	cmd.Env = []string{"PATH=" + sb.path, "HOME=" + home, "TMPDIR=" + tmp,
		"FAKE_UNAME_S=" + sb.uname[0], "FAKE_UNAME_M=" + sb.uname[1],
		fmt.Sprintf("GRAY_RELEASES_URL=%s/cut%d/releases", url, cut)}
	cmd.Stdin = bytes.NewReader(script[:cut])
	cmd.WaitDelay = 5 * time.Second
	_ = cmd.Run() // a cut script may fail, or succeed at doing nothing
	if ctx.Err() != nil {
		return fmt.Sprintf("cut at byte %d: did not finish in time", cut)
	}
	if _, err := os.Stat(filepath.Join(home, ".local")); !os.IsNotExist(err) {
		return fmt.Sprintf("cut at byte %d: made ~/.local", cut)
	}
	if entries, err := os.ReadDir(tmp); err != nil || len(entries) > 0 {
		return fmt.Sprintf("cut at byte %d: left files in TMPDIR (%v)", cut, err)
	}
	return ""
}

// The real gray, built here as cli-all builds it and published for this
// machine, installs and reports its version, with this machine's own uname.
func TestInstallScriptInstallsTheRealGray(t *testing.T) {
	tag := "v0.0.0-test." + randomWord(t)
	out := filepath.Join(t.TempDir(), "gray")
	goCommand(t, []string{"CGO_ENABLED=0"}, "build", "-trimpath", "-ldflags", "-s -w -X main.version="+tag, "-o", out, ".")
	binary, err := os.ReadFile(out)
	require.NoError(t, err)
	asset := "gray-" + runtime.GOOS + "-" + runtime.GOARCH

	sh := installShells(t)[0]
	host := newReleaseHost(t)
	host.publish(tag, map[string][]byte{asset: binary})
	sb := newSandbox(t, "", "")
	require.NoError(t, os.Remove(filepath.Join(sb.bin, "uname")))
	realUname, err := exec.LookPath("uname")
	require.NoError(t, err)
	require.NoError(t, os.Symlink(realUname, filepath.Join(sb.bin, "uname")))
	sb.env["GRAY_RELEASES_URL"] = host.base()
	sb.env["GRAY_VERSION"] = tag

	r := sb.run(t, sh, nil)
	require.Equal(t, 0, r.code, "stdout: %s\nstderr: %s", r.stdout, r.stderr)
	assert.Contains(t, r.stdout, "\n  gray "+tag+" (")
	cmd := exec.Command(filepath.Join(sb.installDir(), "gray"), "version")
	cmd.Env = []string{"HOME=" + sb.home, "GRAY_CONFIG_DIR=" + filepath.Join(sb.home, "config")}
	said, err := cmd.Output()
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(string(said), "gray "+tag+" "), "%q", said)
	assert.Contains(t, string(said), runtime.GOOS+"/"+runtime.GOARCH)
}

// randomWord is a short random word of lower-case letters and digits.
func randomWord(t *testing.T) string {
	t.Helper()
	b := make([]byte, 4)
	_, err := rand.Read(b)
	require.NoError(t, err)
	return hex.EncodeToString(b)
}

// shellcheck finds nothing in install.sh, read as POSIX sh.
func TestInstallScriptPassesShellcheck(t *testing.T) {
	shellcheck, err := exec.LookPath("shellcheck")
	if err != nil {
		missingTool(t, "shellcheck is not installed here")
	}
	out, err := exec.Command(shellcheck, "--shell=sh", "--severity=style", installScript(t)).CombinedOutput()
	assert.NoError(t, err, "%s", out)
}
