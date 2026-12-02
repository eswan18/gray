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

func TestCheckBrowserURL(t *testing.T) {
	for _, ok := range []string{"http://127.0.0.1:40000/start", "https://id.test/oauth/authorize?a=b&c=d"} {
		assert.NoError(t, checkBrowserURL(ok), ok)
	}
	for _, bad := range []string{
		"-a Calculator", "--args", "file:///etc/passwd", "javascript:alert(1)", "http://", "http://x/ y",
		"http://x/\x1b[31m", "http://x/\n", "", "ftp://x/",
	} {
		assert.Error(t, checkBrowserURL(bad), "%q", bad)
	}
}

// The address reaches the program as its one argument, byte for byte, with
// nothing between them to read it: no shell.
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
	u := "http://127.0.0.1:40000/start?x=$(touch%20pwned);`id`&y='z'"
	require.NoError(t, checkBrowserURL(u))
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
	err := startBrowser(filepath.Join(t.TempDir(), "no-such-browser"), "http://127.0.0.1:1/start")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no-such-browser")
}
