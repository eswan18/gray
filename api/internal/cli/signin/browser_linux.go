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

// OpenBrowser opens the local page at path, the start page, with
// xdg-open, in the application for text/html (xdg-mime), which is the
// default browser unless the person chose another; without waiting for it.
// xdg-open reads a path and a file:// address alike; the path is given.
// Without a graphical display (neither DISPLAY nor WAYLAND_DISPLAY set), as
// over SSH, it starts nothing and says so: xdg-open would start a text-mode
// browser. Login then shows the authorization address and suggests gray
// login --no-browser.
//
// A browser confined by snap or flatpak may not be able to read the page;
// it then says the file cannot be found, and the person opens the address
// gray login prints, or runs gray login --no-browser.
func OpenBrowser(path string) error {
	if err := checkPage(path); err != nil {
		return err
	}
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return errors.New("there is no graphical display here (neither DISPLAY nor WAYLAND_DISPLAY is set)")
	}
	program, err := xdgOpen()
	if err != nil {
		return err
	}
	return startBrowser(program, path)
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
