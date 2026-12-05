package deploytest

import (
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
