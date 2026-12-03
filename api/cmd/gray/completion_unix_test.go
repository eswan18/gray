//go:build darwin || linux

package main

import (
	"bytes"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/internal/cli/prefs"
	"github.com/eswan18/gray/api/internal/cli/store"
	"github.com/eswan18/gray/api/internal/cli/store/storetest"
	"github.com/eswan18/gray/api/wire"
)

// bashCompletionScripts are where the bash-completion package keeps the
// helpers cobra's bash script needs (_get_comp_words_by_ref).
var bashCompletionScripts = []string{
	"/usr/share/bash-completion/bash_completion",
	"/etc/bash_completion",
	"/opt/homebrew/etc/profile.d/bash_completion.sh",
	"/usr/local/etc/profile.d/bash_completion.sh",
	"/usr/local/etc/bash_completion",
}

// shellSafe is what bash may insert on the command line from gray's
// completion: letters and digits of any script, and _ . / : @ % + = , -.
var shellSafe = regexp.MustCompile(`^[\p{L}\p{N}_./:@%+=,-]*$`)

// TestBashCompletionInsertsOnlySafeWords runs gray's bash completion, as
// bash runs it at a Tab, against a server whose projects have hostile
// names, and checks what bash would put on the command line: the one
// completion, escaped, or the longest prefix the completions share. None
// may hold anything a shell would read as more than one plain word (Task
// 10 review, I1). It needs bash and the bash-completion package, and skips
// without them, unless GRAY_REQUIRE_BASH_COMPLETION is 1, as in CI's CLI
// job, where it fails instead; it installs nothing.
func TestBashCompletionInsertsOnlySafeWords(t *testing.T) {
	skip := t.Skip
	if os.Getenv(requireBashCompletion) == "1" {
		skip = func(args ...any) { t.Fatalf("%s is 1, and %s", requireBashCompletion, fmt.Sprint(args...)) }
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		skip("bash is not installed here")
	}
	helpers := ""
	for _, p := range bashCompletionScripts {
		if _, err := os.Stat(p); err == nil {
			helpers = p
			break
		}
	}
	if helpers == "" {
		skip("the bash-completion package is not installed here (looked in " + strings.Join(bashCompletionScripts, ", ") + ")")
	}

	gray := buildGray(t)
	names := []string{"Report $(touch gray-x)a", "Report $(touch gray-x)b", "Home Office", "Home Other", "`id`x", "`id`y",
		"a;b", "a;c", "Work", "Workshop", "{a,b}", "~home"}
	var ps []wire.Project
	for i, n := range names {
		ps = append(ps, wire.Project{ID: uuid.MustParse(fmt.Sprintf("5afe0000-0000-4000-8000-%012d", i)), Name: n,
			CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()})
	}
	fake := fakeapi.NewRecorder()
	t.Cleanup(fake.Close)
	for range 20 {
		fake.Reply(http.MethodGet, "/api/v1/projects", fakeapi.OK(ps))
	}
	configDir := filepath.Join(t.TempDir(), "config")
	server, err := prefs.ParseServer(fake.URL)
	require.NoError(t, err)
	st := store.Open(store.Options{ConfigDir: configDir, Dir: prefs.ServerDir(configDir, server),
		Account: prefs.ServerKey(server), Keychain: storetest.NewMemoryKeychain(), Choice: store.ChooseFile})
	require.NoError(t, st.Save(store.Tokens{Access: store.NewSecret("acc-" + uuid.NewString()),
		Refresh: store.NewSecret("ref-" + uuid.NewString()), ExpiresAt: time.Now().Add(time.Hour),
		Scope: "gray:read gray:write", ClientID: "gray-cli", TokenURL: "http://127.0.0.1:9/oauth/token"}))

	script := filepath.Join(t.TempDir(), "gray.bash")
	out, err := exec.Command(gray, "completion", "bash").Output()
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(script, out, 0o600))
	work := t.TempDir()

	for _, typed := range []string{"", "Rep", "Home", "`", "5afe", "W", "a"} {
		for _, compType := range []int{9, 63, 37} {
			t.Run(fmt.Sprintf("%q, COMP_TYPE %d", typed, compType), func(t *testing.T) {
				const run = `source "$HELPERS"; source "$SCRIPT"
COMP_WORDS=(gray project rm "$TYPED"); COMP_CWORD=3
COMP_LINE="gray project rm $TYPED"; COMP_POINT=${#COMP_LINE}
__start_gray
for c in "${COMPREPLY[@]}"; do printf '%s\0' "$c"; done`
				cmd := exec.Command(bash, "--norc", "--noprofile", "-c", run)
				cmd.Dir = work
				cmd.Env = []string{"PATH=" + filepath.Dir(gray) + ":/usr/bin:/bin", "HOME=" + t.TempDir(),
					"GRAY_CONFIG_DIR=" + configDir, "GRAY_SERVER=" + fake.URL, "GRAY_TOKEN_STORE=file",
					"HELPERS=" + helpers, "SCRIPT=" + script, "TYPED=" + typed, fmt.Sprintf("COMP_TYPE=%d", compType),
					"COLUMNS=200"}
				var stdout, stderr bytes.Buffer
				cmd.Stdout, cmd.Stderr = &stdout, &stderr
				require.NoError(t, cmd.Run(), stderr.String())
				var reply []string
				for _, c := range strings.Split(stdout.String(), "\x00") {
					if c != "" {
						reply = append(reply, c)
					}
				}
				inserted := commonPrefix(reply)
				if compType == 37 || len(reply) == 1 {
					// Each is inserted whole.
					for _, c := range reply {
						assert.Regexp(t, shellSafe, c, "bash would insert %q", c)
					}
				} else {
					assert.Regexp(t, shellSafe, inserted, "bash would insert %q, the prefix of %q", inserted, reply)
				}
				_, err := os.Stat(filepath.Join(work, "gray-x"))
				assert.True(t, os.IsNotExist(err), "the completion ran a command")
			})
		}
	}
}

// commonPrefix is the longest prefix every one of ss shares, as bash
// inserts it when a Tab finds several completions.
func commonPrefix(ss []string) string {
	if len(ss) == 0 {
		return ""
	}
	p := ss[0]
	for _, s := range ss[1:] {
		for !strings.HasPrefix(s, p) {
			p = p[:len(p)-1]
		}
	}
	return p
}
