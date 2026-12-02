package signin

// openProgram is macOS's open, by its absolute path, so that no PATH can
// put another program in its place.
const openProgram = "/usr/bin/open"

// OpenBrowser opens u, which must be an http or https address, in the
// default browser, with /usr/bin/open, without waiting for it.
func OpenBrowser(u string) error {
	if err := checkBrowserURL(u); err != nil {
		return err
	}
	return startBrowser(openProgram, u)
}
