package signin

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"syscall"
)

// xdgOpenDirs are where xdg-open is looked for, in order: the system's own
// directories, rather than PATH, so that gray chooses which xdg-open runs.
// That is as far as gray's choice goes: xdg-open is itself a shell script,
// which consults PATH and $BROWSER to choose the browser it starts. Anyone
// who can set those for the person already controls the person's shell.
var xdgOpenDirs = []string{"/usr/bin", "/bin", "/usr/local/bin"}

// xdgOpen is the xdg-open found, once.
var xdgOpen = sync.OnceValues(func() (string, error) { return findXDGOpen(xdgOpenDirs) })

// OpenBrowser opens u, which must be an http or https address, in the
// default browser with xdg-open, without waiting for it. Without a
// graphical display (neither DISPLAY nor WAYLAND_DISPLAY set), as over SSH,
// it starts nothing and says so: xdg-open would start a text-mode browser.
// Login then shows the authorization address and suggests gray login
// --no-browser.
func OpenBrowser(u string) error {
	if err := checkBrowserURL(u); err != nil {
		return err
	}
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return errors.New("there is no graphical display here (neither DISPLAY nor WAYLAND_DISPLAY is set)")
	}
	program, err := xdgOpen()
	if err != nil {
		return err
	}
	return startBrowser(program, u)
}

// findXDGOpen returns the first xdg-open in dirs that is a regular,
// executable file owned by root and writable by no one else.
func findXDGOpen(dirs []string) (string, error) {
	for _, dir := range dirs {
		p := filepath.Join(dir, "xdg-open")
		info, err := os.Stat(p)
		if err != nil {
			continue
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		mode := info.Mode()
		if !ok || !mode.IsRegular() || mode&0o111 == 0 || mode&0o022 != 0 || st.Uid != 0 {
			continue
		}
		return p, nil
	}
	return "", errors.New("xdg-open, owned by root, is not in /usr/bin, /bin or /usr/local/bin")
}
