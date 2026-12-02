package signin

import (
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"strings"
)

// checkBrowserURL refuses an address that is not a plain http or https URL
// before it goes to a browser program: one that could be read as an
// option, or that holds white space or a control character.
func checkBrowserURL(u string) error {
	parsed, err := url.Parse(u)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" ||
		strings.HasPrefix(u, "-") || strings.ContainsFunc(u, func(r rune) bool { return r <= ' ' || r == 0x7f }) {
		return errors.New("signin: not an address to open in a browser")
	}
	return nil
}

// startBrowser runs program with the address as its one argument, never
// through a shell, with no standard streams (so a text-mode browser cannot
// take the terminal), and does not wait for it: a goroutine reaps it.
func startBrowser(program, u string) error {
	cmd := exec.Command(program, u)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("running %s: %w", program, err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
