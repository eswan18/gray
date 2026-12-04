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

.PHONY: types types-check repeat-cases repeat-cases-check cli install uninstall cli-all cli-check cli-test image smoke-image web-install web-check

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

# smoke-image builds IMAGE and runs scripts/smoke-image.sh against it.
smoke-image: image
	scripts/smoke-image.sh $(IMAGE)

# The web app (web/). npm ci installs exactly the lockfile's packages and
# runs none of their install scripts (web/.npmrc).
web-install:
	cd web && npm ci

# web-check runs what the Web job runs before its end-to-end suite. The
# build's own test (test:dist) reads web/dist, so it comes after the build.
web-check:
	cd web && npm run lint && npm run format:check && npm run typecheck && npm test && npm run build && npm run test:dist
