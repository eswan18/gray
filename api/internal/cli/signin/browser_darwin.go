package signin

// openProgram is macOS's open, by its absolute path, so that no PATH can
// put another program in its place.
const openProgram = "/usr/bin/open"

// OpenBrowser opens the local page at path, the start page, with
// /usr/bin/open, without waiting for it: as a double click would, in the
// application LaunchServices has for HTML, which is the default browser
// unless the person chose another for .html files. The path, not a
// file:// address, is given: open reads a path as a file whatever it
// holds.
func OpenBrowser(path string) error {
	if err := checkPage(path); err != nil {
		return err
	}
	return startBrowser(openProgram, path)
}
