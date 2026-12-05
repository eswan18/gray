package deploytest

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// TestOneGoToolchain holds api/go.mod's toolchain line to the Go release
// the image is built with. Without the line, CI and a gray built by make
// install took the first release of the go line's minor version, 1.26.0,
// and so the standard library's bugs that later patch releases fixed,
// while the image was built with the newest. With it, setup-go and the go
// command both take the release named, and this test keeps the Dockerfile
// from drifting from it. It reads the two files only.
func TestOneGoToolchain(t *testing.T) {
	root := repoRoot(t)
	read := func(path string) string {
		b, err := os.ReadFile(filepath.Join(root, path))
		if err != nil {
			t.Fatalf("reading %s: %v", path, err)
		}
		return string(b)
	}
	mod := regexp.MustCompile(`(?m)^toolchain go(\d+\.\d+\.\d+)$`).FindStringSubmatch(read("api/go.mod"))
	if mod == nil {
		t.Fatal("api/go.mod has no toolchain line naming a patch release")
	}
	image := regexp.MustCompile(`(?m)^FROM golang:(\d+\.\d+\.\d+)-`).FindAllStringSubmatch(read("Dockerfile"), -1)
	if len(image) != 1 {
		t.Fatalf("Dockerfile: %d stages FROM golang:<release>, want 1", len(image))
	}
	if image[0][1] != mod[1] {
		t.Errorf("the image is built with Go %s, but api/go.mod's toolchain line names %s: change them together", image[0][1], mod[1])
	}
}
