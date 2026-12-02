# The web app's TypeScript types, generated from the Go wire types by
# api/cmd/gentypes. gentypes runs inside the api module, so TYPES_FILE is
# relative to api/. Until web/ exists the file is kept beside the Go types,
# api/wire/types.gen.ts; once it does, TYPES_FILE becomes
# ../web/src/api/types.gen.ts.
TYPES_FILE := wire/types.gen.ts

# VERSION is stamped into the gray binary; make cli VERSION=v1.2.3 sets it.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

.PHONY: types types-check cli

# types writes TYPES_FILE.
types:
	cd api && go run ./cmd/gentypes -o $(TYPES_FILE)

# types-check fails, printing what differs, when TYPES_FILE is out of date.
types-check:
	cd api && go run ./cmd/gentypes -check $(TYPES_FILE)

# cli builds the command-line client, bin/gray. It is pure Go: CGO_ENABLED=0
# keeps it so, and the server's cgo never reaches it.
cli:
	cd api && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o ../bin/gray ./cmd/gray
