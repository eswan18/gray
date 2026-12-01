# The web app's TypeScript types, generated from the Go wire types by
# api/cmd/gentypes. gentypes runs inside the api module, so TYPES_FILE is
# relative to api/. Until web/ exists the file is kept beside the Go types,
# api/wire/types.gen.ts; once it does, TYPES_FILE becomes
# ../web/src/api/types.gen.ts.
TYPES_FILE := wire/types.gen.ts

.PHONY: types types-check

# types writes TYPES_FILE.
types:
	cd api && go run ./cmd/gentypes -o $(TYPES_FILE)

# types-check fails, printing what differs, when TYPES_FILE is out of date.
types-check:
	cd api && go run ./cmd/gentypes -check $(TYPES_FILE)
