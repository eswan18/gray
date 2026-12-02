package signin

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The page's path reaches the program as its one argument, byte for byte,
// with nothing between them to read it: no shell.
func TestStartBrowserPassesOneArgument(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake browser is a shell script")
	}
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "argv")
	program := filepath.Join(dir, "browser")
	require.NoError(t, os.WriteFile(program, []byte("#!/bin/sh\nprintf '%s\\n' \"$#\" \"$@\" > \""+out+".tmp\"\nmv \""+out+".tmp\" \""+out+"\"\n"), 0o700))
	u := "/tmp/gray-sign-in-$(touch pwned);`id`'z'/sign-in.html"
	require.NoError(t, checkPage(u))
	require.NoError(t, startBrowser(program, u))
	end := time.Now().Add(20 * time.Second)
	var data []byte
	for {
		var err error
		if data, err = os.ReadFile(out); err == nil || time.Now().After(end) {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	assert.Equal(t, "1\n"+u+"\n", string(data))
	assert.NoFileExists(t, filepath.Join(dir, "pwned"))
}

func TestStartBrowserReportsAMissingProgram(t *testing.T) {
	err := startBrowser(filepath.Join(t.TempDir(), "no-such-browser"), "/tmp/gray-sign-in-1/sign-in.html")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no-such-browser")
}

func TestOnlyAPageIsOpened(t *testing.T) {
	for _, p := range []string{"/tmp/gray-sign-in-1/sign-in.html", "/var/folders/x y/T/gray-sign-in-2/sign-in.html"} {
		assert.NoError(t, checkPage(p), p)
	}
	for _, p := range []string{"http://127.0.0.1:4000/start/abc", "file:///tmp/a/sign-in.html", "-a Terminal",
		"tmp/sign-in.html", "/tmp/../etc/sign-in.html", "/tmp/sign-in.txt", "/tmp/a\nb.html", "/tmp/a\x1b.html", ""} {
		assert.Error(t, checkPage(p), "%q", p)
	}
}
