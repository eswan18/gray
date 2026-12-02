package signin

import (
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
)

// checkPage refuses anything but the absolute, clean path of a local .html
// page (the start page, page.go) before it goes to a browser program: a
// path that could be read as an option or as an address, or that holds a
// control character. A browser program is never given an address: the
// arguments of a program can be read by every user of the machine.
func checkPage(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || !strings.HasSuffix(path, ".html") ||
		strings.HasPrefix(path, "-") || strings.ContainsFunc(path, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		return errors.New("signin: not a page to open in a browser")
	}
	return nil
}

// startBrowser runs program with the page's path as its one argument, never
// through a shell, with no standard streams (so a text-mode browser cannot
// take the terminal), and does not wait for it: a goroutine reaps it.
func startBrowser(program, path string) error {
	cmd := exec.Command(program, path)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("running %s: %w", program, err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
