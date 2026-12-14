# The web app's TypeScript types, generated from the Go types of api/wire
# by api/cmd/gentypes. gentypes runs inside the api module, so TYPES_FILE is
# relative to api/.
TYPES_FILE := ../web/src/api/types.gen.ts

# VERSION is stamped into the gray binary; make cli VERSION=v1.2.3 sets it.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

# The server's image. IMAGE is the local name it is built as. GIT_SHA, this
# checkout's short commit, is stamped into the binary and logged as its
# build. PLATFORM, when set, builds for that platform rather than this
# machine's: PLATFORM=linux/amd64 builds the cluster's, under emulation on
# an arm64 machine.
IMAGE ?= gray:local
GIT_SHA ?= $(shell git rev-parse --short HEAD)
PLATFORM ?=

# CLI_TARGETS are the platforms the gray binary is built for, each GOOS/GOARCH.
# Windows is only compiled (cli-check): gray does not support it yet.
CLI_TARGETS := darwin/arm64 darwin/amd64 linux/amd64 linux/arm64
CLI_LDFLAGS = -s -w -X main.version=$(VERSION)

# The browser the web app's end-to-end suite (api/internal/webtest) drives:
# Chrome for Testing's chrome-headless-shell, pinned by version and by the
# SHA-256 of each platform's archive, as scripts/fetch-chrome.sh downloads it
# from storage.googleapis.com/chrome-for-testing-public/<version>/<platform>/.
# Google publishes no checksums for these archives, so each value below was
# computed when the version was pinned, from the archive then downloaded,
# whose MD5 matched the one Google's storage reports for it (x-goog-hash);
# an archive that differs fails the script. The version is the newest Stable
# release at least a week old when it was pinned (158.0.8127.91, published
# 2026-11-22, pinned 2026-12-03), resolved from
#   https://googlechromelabs.github.io/chrome-for-testing/known-good-versions.json
# and the Last-Modified of each archive. internal/webtest reads these lines:
# keep each on one line, in this form.
CHROME_VERSION := 158.0.8127.91
CHROME_SHA256_LINUX64 := 95fd6e7f5c7244545102abd33ae7a01b58d84e19e646416a5a50f34d13c92a01
CHROME_SHA256_LINUX_ARM64 := 8d7a9a98ef485a4bf084381a46f54feb19636b7c7eb6d30ddac631ac2397d680
CHROME_SHA256_MAC_ARM64 := 24b1a428a745e8ec69b3d299af0f1ec33b2f8e6a34e19bffe723cbbacd718baa
CHROME_SHA256_MAC_X64 := a15b97a52366001b9c59d74b1265e8e5d12f2dae29cbf8314af491fd0243ff40

.PHONY: types types-check repeat-cases repeat-cases-check typed-cases typed-cases-check server-deps server-deps-check cli install uninstall cli-all cli-check cli-test image smoke-image image-created web-install web-check e2e-browser web-e2e test-cpu-limited

# types writes TYPES_FILE.
types:
	cd api && go run ./cmd/gentypes -o $(TYPES_FILE)

# types-check fails, printing what differs, when TYPES_FILE is out of date.
types-check:
	cd api && go run ./cmd/gentypes -check $(TYPES_FILE)

# repeat-cases writes web/src/lib/repeat-cases.gen.json: every case of the
# CLI's tests of its repeat words (api/internal/cli/dates: Describe,
# SkipWarning, Ordinal, Every) and thousands more, with what the Go gives
# for each, which web/src/lib/repeat.test.ts holds the web app's port to.
# repeat-cases-check fails, naming the first line that differs, when the
# file is out of date; go test ./... runs the same check (TestWebRepeatCases).
repeat-cases:
	cd api && CGO_ENABLED=0 go test -count=1 -run '^TestWebRepeatCases$$' ./internal/cli/dates -update

repeat-cases-check:
	cd api && CGO_ENABLED=0 go test -count=1 -run '^TestWebRepeatCases$$' ./internal/cli/dates

# typed-cases writes web/src/lib/typed/typed-cases.gen.json and fold.gen.ts:
# every case of typed entry's Go tests (api/internal/cli/typed) and thousands
# more, with the Go's result for each, and the case folding names compare
# by, which web/src/lib/typed holds the web app's port to.
# typed-cases-check fails, naming the first line that differs, when either
# is out of date; go test ./... runs the same check (TestWebTypedCases).
typed-cases:
	cd api && CGO_ENABLED=0 go test -count=1 -run '^TestWebTypedCases$$' ./internal/cli/typed -update

typed-cases-check:
	cd api && CGO_ENABLED=0 go test -count=1 -run '^TestWebTypedCases$$' ./internal/cli/typed

# test-cpu-limited runs the Go module's tests with this run's Postgres
# containers held to half a CPU and GOMAXPROCS=1, as before a pull request
# that adds or changes a database test (api/CLAUDE.md, "Commands");
# PKGS narrows it, ./... by default.
test-cpu-limited:
	scripts/cpu-limited-tests.sh $(PKGS)

# server-deps writes api/cmd/gray-server/deps.txt: the roots of the server's
# dependencies outside the module, which the Dockerfile's build stage
# compiles before the server's source arrives. server-deps-check fails,
# naming what is missing or extra, when it is out of date; go test ./...
# runs the same check (TestServerDeps).
server-deps:
	cd api && go test -count=1 -run '^TestServerDeps$$' ./cmd/gray-server -update

server-deps-check:
	cd api && go test -count=1 -run '^TestServerDeps$$' ./cmd/gray-server

# cli builds the command-line client for this machine, bin/gray. It is pure
# Go: CGO_ENABLED=0 keeps it so, and the server's cgo never reaches it.
cli:
	cd api && CGO_ENABLED=0 go build -trimpath -ldflags "$(CLI_LDFLAGS)" -o ../bin/gray ./cmd/gray

# install builds gray and copies it to BINDIR, ~/.local/bin unless you say
# otherwise (`make install BINDIR=/usr/local/bin`). It installs nothing else
# and never needs root for the default. uninstall removes that file.
BINDIR ?= $(HOME)/.local/bin
install: cli
	mkdir -p "$(BINDIR)"
	install -m 0755 bin/gray "$(BINDIR)/gray"
	@echo "installed $(BINDIR)/gray ($(VERSION))"
	@case ":$$PATH:" in *":$(BINDIR):"*) ;; *) echo "note: $(BINDIR) is not on your PATH";; esac

uninstall:
	rm -f "$(BINDIR)/gray"

# cli-all builds gray for each of CLI_TARGETS, as bin/gray-<os>-<arch>.
cli-all:
	@set -e; for target in $(CLI_TARGETS); do \
		os=$${target%/*}; arch=$${target#*/}; \
		echo "building bin/gray-$$os-$$arch"; \
		(cd api && CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath -ldflags "$(CLI_LDFLAGS)" \
			-o ../bin/gray-$$os-$$arch ./cmd/gray); \
	done

# cli-check vets the CLI's packages, their tests included, with cgo off for
# each of CLI_TARGETS and for windows/amd64, then compiles gray for
# windows/amd64, which keeps the code that differs by operating system
# complete there.
cli-check:
	@set -e; for target in $(CLI_TARGETS) windows/amd64; do \
		os=$${target%/*}; arch=$${target#*/}; \
		echo "go vet for $$os/$$arch"; \
		(cd api && CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go vet ./cmd/gray/... ./internal/cli/...); \
	done
	@echo "compiling gray for windows/amd64"
	cd api && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /dev/null ./cmd/gray

# cli-test runs the CLI's own tests with cgo off, as the binary is built:
# they need no Docker and no network but the module cache. The end-to-end
# tests against the real server (internal/clitest) need cgo and Docker, and
# run with the rest of the module.
cli-test:
	cd api && CGO_ENABLED=0 go test -count=1 ./cmd/gray/... ./internal/cli/...

# image builds IMAGE from the Dockerfile.
image:
	docker build $(if $(PLATFORM),--platform $(PLATFORM)) --build-arg GIT_SHA=$(GIT_SHA) --tag $(IMAGE) .

# smoke-image builds IMAGE and runs scripts/smoke-image.sh against it, then
# scripts/image-created.sh, as image-created does.
smoke-image: image
	scripts/smoke-image.sh $(IMAGE)
	scripts/image-created.sh

# image-created runs scripts/image-created.sh: the Dockerfile built twice
# with the mainline build's pinned BuildKit, the second time as the next
# commit's build, whose image must be the newer. It builds for this machine,
# whatever PLATFORM says.
image-created:
	scripts/image-created.sh

# The web app (web/). npm ci installs exactly the lockfile's packages and
# runs none of their install scripts (web/.npmrc).
web-install:
	cd web && npm ci

# web-check runs what CI's Web checks job runs after its install. The
# build's own test (test:dist) reads web/dist, so it comes after the build.
web-check:
	cd web && npm run lint && npm run format:check && npm run typecheck && npm test && npm run build && npm run test:dist

# e2e-browser puts the pinned browser for this machine in bin/chrome/ (and
# its verified archive in bin/chrome-archives/), downloading it only when it
# is missing. The end-to-end suite never downloads anything itself.
e2e-browser:
	scripts/fetch-chrome.sh $(CHROME_VERSION) linux64=$(CHROME_SHA256_LINUX64) \
		linux-arm64=$(CHROME_SHA256_LINUX_ARM64) mac-arm64=$(CHROME_SHA256_MAC_ARM64) \
		mac-x64=$(CHROME_SHA256_MAC_X64)

# web-e2e builds the web app and runs the end-to-end suite against it in the
# pinned browser. It needs web-install first, Docker and a C compiler, and
# the network once, for the browser. go test ./... skips the suite when the
# build or the browser is missing; here it fails instead.
web-e2e: e2e-browser
	cd web && npm run build
	cd api && GRAY_REQUIRE_BROWSER=1 GRAY_REQUIRE_DOCKER=1 GRAY_WEB_DIST="$(CURDIR)/web/dist" \
		go test -count=1 -timeout 20m ./internal/webtest/
