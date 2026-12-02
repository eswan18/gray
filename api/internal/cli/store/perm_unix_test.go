//go:build darwin || linux

package store

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeInfo is a FileInfo with the owner and mode a test chooses, for what a
// test that is not root cannot make: a file another user owns.
type fakeInfo struct {
	mode fs.FileMode
	sys  any
}

func (f fakeInfo) Name() string       { return "tokens.json" }
func (f fakeInfo) Size() int64        { return 0 }
func (f fakeInfo) Mode() fs.FileMode  { return f.mode }
func (f fakeInfo) ModTime() time.Time { return time.Time{} }
func (f fakeInfo) IsDir() bool        { return false }
func (f fakeInfo) Sys() any           { return f.sys }

func TestCheckPrivate(t *testing.T) {
	me := uint32(os.Getuid())
	tests := []struct {
		name string
		info fakeInfo
		want string // "" for no error
	}{
		{"mine, 0600", fakeInfo{0o600, &syscall.Stat_t{Uid: me}}, ""},
		{"mine, 0400", fakeInfo{0o400, &syscall.Stat_t{Uid: me}}, ""},
		{"another user's, 0600", fakeInfo{0o600, &syscall.Stat_t{Uid: me + 1}}, "belongs to another user"},
		{"mine, group can read", fakeInfo{0o640, &syscall.Stat_t{Uid: me}}, "chmod 600 /x/tokens.json"},
		{"mine, others can write", fakeInfo{0o602, &syscall.Stat_t{Uid: me}}, "chmod 600 /x/tokens.json"},
		{"no owner to be found", fakeInfo{0o600, nil}, "cannot tell who owns"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkPrivate("/x/tokens.json", tt.info)
			if tt.want == "" {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.want)
			assert.Contains(t, err.Error(), "/x/tokens.json")
		})
	}
}

func TestAFileAnotherUserOwnsIsRefused(t *testing.T) {
	// Only root can give a file away, so this runs only as root (as in a
	// container); TestCheckPrivate covers the rule everywhere.
	if os.Getuid() != 0 {
		t.Skip("needs root to give a file to another user")
	}
	config := t.TempDir()
	dir := filepath.Join(config, "server")
	s := Open(Options{ConfigDir: config, Dir: dir, Account: "https://app.test", Keychain: NoKeychain{}})
	require.NoError(t, s.Save(Tokens{Access: NewSecret("acc-" + randomHex(t, 8)), ClientID: "c",
		TokenURL: "https://id.test/oauth/token", ExpiresAt: time.Date(2026, 12, 1, 10, 30, 0, 0, time.UTC)}))
	path := filepath.Join(dir, "tokens.json")
	require.NoError(t, os.Lchown(path, 4242, 4242))
	_, ok, err := s.Load()
	require.Error(t, err)
	assert.False(t, ok)
	assert.Contains(t, err.Error(), "belongs to another user (uid 4242)")
}

func TestOpeningALinkFails(t *testing.T) {
	// The second layer of readPrivate's refusal of links: a link swapped in
	// after its Lstat is refused by the open itself.
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	require.NoError(t, os.WriteFile(target, []byte("x"), 0o600))
	link := filepath.Join(dir, "link")
	require.NoError(t, os.Symlink(target, link))
	f, err := os.OpenFile(link, os.O_RDONLY|noFollow, 0)
	if f != nil {
		f.Close()
	}
	assert.Error(t, err)
}
