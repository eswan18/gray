package deploytest

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The Go stage compiles every package outside the module that the server
// links in a layer of its own, before the source arrives: the roots
// api/cmd/gray-server/deps.txt names, which cmd/gray-server's TestServerDeps
// holds to the server's imports. Then it copies the source and builds the
// server, with the same environment, so that Go's cache keys match and only
// the module's own packages compile. This reads the Dockerfile only.
func TestTheImageCompilesTheServersDependenciesFirst(t *testing.T) {
	var build dockerStage
	for _, s := range readDockerfile(t) {
		if s.name == "build" {
			build = s
		}
	}
	if build.name == "" {
		t.Fatal("Dockerfile: no build stage")
	}
	at := func(keyword, args string) int {
		for i, in := range build.body {
			if in.keyword == keyword && in.args == args {
				return i
			}
		}
		return -1
	}
	prefixAt := func(keyword, prefix string) int {
		for i, in := range build.body {
			if in.keyword == keyword && strings.HasPrefix(in.args, prefix) {
				return i
			}
		}
		return -1
	}
	steps := []struct {
		what string
		at   int
	}{
		{"ENV CGO_ENABLED=1 GOFLAGS=-trimpath", at("ENV", "CGO_ENABLED=1 GOFLAGS=-trimpath")},
		{"COPY api/go.mod api/go.sum ./", at("COPY", "api/go.mod api/go.sum ./")},
		{"COPY api/cmd/gray-server/deps.txt cmd/gray-server/", at("COPY", "api/cmd/gray-server/deps.txt cmd/gray-server/")},
		{"RUN go build $(sed -e '/^#/d' cmd/gray-server/deps.txt)", prefixAt("RUN", "go build $(sed -e '/^#/d' cmd/gray-server/deps.txt) ")},
		{"COPY api/ ./", at("COPY", "api/ ./")},
		{"RUN go build of ./cmd/gray-server", prefixAt("RUN", `go build -ldflags "-s -w -X main.version=${GIT_SHA}" -o /out/gray-server ./cmd/gray-server`)},
	}
	for i, st := range steps {
		if st.at < 0 {
			t.Errorf("Dockerfile: the build stage has no %s", st.what)
		} else if i > 0 && steps[i-1].at >= 0 && st.at <= steps[i-1].at {
			t.Errorf("Dockerfile: the build stage has %s before %s", st.what, steps[i-1].what)
		}
	}
	// Nothing between the two builds may change their environment.
	for _, in := range build.body {
		if in.keyword == "ENV" && in.args != "CGO_ENABLED=1 GOFLAGS=-trimpath" {
			t.Errorf("Dockerfile: the build stage sets ENV %s; the dependencies' layer and the server's build "+
				"must share one environment", in.args)
		}
	}
}

// The runtime stage's last layer is the server's binary, the one layer new
// for every commit, since the binary embeds GIT_SHA: an image's created time
// is its last layer's, and staging's Image Updater
// (k8s/argocd/image-updater.yaml) takes the newest build by exactly that
// time. Were the last layer one the cache keeps between commits, such as the
// web app's, every commit that leaves it alone would get the same time.
// scripts/image-created.sh checks what BuildKit makes of this order.
func TestTheBinarysLayerIsTheImagesLast(t *testing.T) {
	stages := readDockerfile(t)
	runtime := stages[len(stages)-1]
	last := -1
	for i, in := range runtime.body {
		switch in.keyword {
		case "RUN", "COPY", "ADD", "WORKDIR":
			last = i
		}
	}
	const binary = "--link --from=build /out/gray-server /app/gray-server"
	if last < 0 || runtime.body[last].keyword != "COPY" || runtime.body[last].args != binary {
		got := "nothing"
		if last >= 0 {
			got = runtime.body[last].keyword + " " + runtime.body[last].args
		}
		t.Errorf("Dockerfile: the runtime stage's last layer is %s, want COPY %s", got, binary)
	}
}

// The check of what BuildKit makes of that order runs in the Image job,
// after its build and smoke test, and in make smoke-image, as the
// image-created target runs it alone.
func TestTheNextCommitsImageIsCheckedNewer(t *testing.T) {
	const check = "scripts/image-created.sh"
	runs := readWorkflow(t).Jobs["image"].runs()
	if len(runs) == 0 || runs[len(runs)-1] != check {
		t.Errorf("the Image job's run steps are %q, want the last to be %s", runs, check)
	}

	makefile, err := os.ReadFile(filepath.Join(repoRoot(t), "Makefile"))
	if err != nil {
		t.Fatalf("deploytest: %v", err)
	}
	if !regexp.MustCompile(`(?m)^image-created:\n\t` + regexp.QuoteMeta(check) + `$`).Match(makefile) {
		t.Errorf("Makefile: want an image-created target running %s", check)
	}
	m := regexp.MustCompile(`(?m)^smoke-image: image\n((?:\t.*\n)+)`).FindSubmatch(makefile)
	if m == nil || !slices.Contains(strings.Split(strings.TrimSpace(string(m[1])), "\n\t"), check) {
		t.Errorf("Makefile: make smoke-image does not run %s", check)
	}
}
