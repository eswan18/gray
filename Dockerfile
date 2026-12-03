# The server's image, one for every environment (staging, production and
# previews): /app/gray-server and nothing else of Gray's. Nothing
# environment-specific is built in; the environment gives the configuration
# at run time. The same binary migrates (`/app/gray-server migrate`, as the
# migrate Job and a preview's initContainer run it) and serves (the default
# command).
#
# Build argument (optional; a bare `docker build .` works):
#   GIT_SHA   the commit's short SHA, stamped into the binary as main.version
#             and logged as build when it starts. Default "unknown".
#
# There is no `# syntax=` line: it would pull a BuildKit frontend image by a
# tag, unpinned, and the built-in frontend reads this file.
#
# Both stages are Debian 13 (trixie), so the runtime's glibc is the one the
# binary was linked against. The server needs cgo: the filter parser is
# Postgres's own C parser (pganalyze/pg_query_go).

# golang:1.26.11-trixie, pinned by the digest of its multi-platform index, as
# `docker buildx imagetools inspect golang:1.26.11-trixie` prints it. 1.26.11
# is the newest 1.26 patch release; api/go.mod asks for 1.26.
FROM golang:1.26.11-trixie@sha256:9d04cecbc3a5e9781700b86e19d52cb120f13a4bd201f5efb35de29e4c25ba1d AS build
WORKDIR /src/api
ENV CGO_ENABLED=1 GOFLAGS=-trimpath

COPY api/go.mod api/go.sum ./

# Fetch and compile the heavy dependencies before the source arrives, above
# all the parser's C, the slowest step of a cold build. This layer changes
# only with go.mod and go.sum, so the registry cache keeps it between
# commits, while the build below runs on every one. The environment above
# must stay the same for both, or Go's cache keys differ and nothing is
# reused. A package listed here that leaves go.mod fails this step: delete it
# here too. The downloaded archives are deleted once unpacked, since nothing
# reads them again.
RUN go build \
      github.com/pganalyze/pg_query_go/v6 \
      github.com/jackc/pgx/v5/pgxpool \
      github.com/golang-migrate/migrate/v4 \
    && find /go/pkg/mod/cache/download -name '*.zip' -delete

COPY api/ ./

ARG GIT_SHA=unknown
RUN go build -ldflags "-s -w -X main.version=${GIT_SHA}" -o /out/gray-server ./cmd/gray-server

# gcr.io/distroless/base-nossl-debian13:latest, pinned by the digest of its
# multi-platform index, as
# `docker buildx imagetools inspect gcr.io/distroless/base-nossl-debian13:latest`
# prints it. It holds glibc, the CA bundle
# (/etc/ssl/certs/ca-certificates.crt) and tzdata, and no shell or package
# manager. nossl, because Go's TLS needs no libssl.
FROM gcr.io/distroless/base-nossl-debian13:latest@sha256:f21fdfe4ede467d9ea8a6caaec1f8381ea4502243a3e8bb1c43df80c6fbaaeae

# Owned by root and read-only to the server's user: nothing in the image is
# written at run time, and the cluster runs it with a read-only root file
# system.
COPY --from=build /out/gray-server /app/gray-server

# The user is set here, not only in the manifests' securityContext, because
# a preview's migrate initContainer (bifrost) gets no securityContext.
USER 1001
EXPOSE 3000
CMD ["/app/gray-server", "serve"]
