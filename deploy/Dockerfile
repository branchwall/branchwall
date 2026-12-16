# syntax=docker/dockerfile:1
# Branchwall server image.
#
#   docker build -f deploy/Dockerfile -t branchwall .
#   docker run -p 8080:8080 -v branchwall-data:/data -e BRANCHWALL_ADMIN_PASSWORD=… branchwall
#
# Base: gcr.io/distroless/static, nonroot. The server is one static Go binary
# (modernc.org/sqlite is pure Go, so CGO_ENABLED=0), and the web pages are
# embedded in it, so the image needs no shell, libc or package manager. It
# carries CA certificates (for api.github.com) and tzdata; the binary also
# embeds tzdata (-tags timetzdata) so timezone settings work regardless.
#
# No HEALTHCHECK: distroless has no shell or curl to run one, and adding a
# probe binary only for that would undo the point of the base. The server
# serves GET /healthz; let the orchestrator probe it (compose healthcheck
# from a sidecar, Kubernetes httpGet, or an uptime monitor). Docker's own
# restart policy still covers crashes.

# Both base images are pinned by digest: a tag can be moved to other bytes,
# a digest cannot. The tag stays in the same line, for people and for
# Dependabot (.github/dependabot.yml), which refreshes the digests. To update
# one by hand, take the multi-arch index digest of the tag from the registry:
#   docker buildx imagetools inspect golang:1.26.0 | grep -m1 Digest
#   docker buildx imagetools inspect gcr.io/distroless/static-debian12:nonroot | grep -m1 Digest
# The golang tag must be go.mod's exact Go version, so the server in the image
# is byte-for-byte the release's branchwall-server binary; the build below
# stops if they differ. Change both together (docs/releasing.md).

# golang:1.26.0
FROM --platform=$BUILDPLATFORM golang:1.27.5@sha256:69a66737734b5ce5a8fd0d5f4a6f2cfa052d4c5771d9617947b0603680551deb AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN want="go$(sed -n 's/^go //p' go.mod)"; have="$(go env GOVERSION)"; \
    [ "$have" = "$want" ] || { echo "error: the golang base image has $have but go.mod says $want; update deploy/Dockerfile and go.mod together" >&2; exit 1; }
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
ARG TARGETOS TARGETARCH
# The same flags as `make server` (see the Makefile): version, commit and
# build source in pkg/buildinfo, reproducible. SOURCE=official is passed only
# by the release workflow; `make docker` and plain `docker build` are self-built.
ARG VERSION=dev
ARG COMMIT=
ARG SOURCE=self-built
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    BI=github.com/branchwall/branchwall/pkg/buildinfo; \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -buildvcs=false -tags timetzdata \
      -ldflags "-s -w -buildid= -X $BI.Version=${VERSION} -X $BI.Commit=${COMMIT} -X $BI.Source=${SOURCE}" \
      -o /out/branchwall-server ./cmd/branchwall-server \
 && mkdir -p /out/data

# gcr.io/distroless/static-debian12:nonroot
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
LABEL org.opencontainers.image.source="https://github.com/branchwall/branchwall" \
      org.opencontainers.image.title="branchwall-server" \
      org.opencontainers.image.description="Branchwall: a TV dashboard of the team's Claude Code sessions"
COPY --from=build /out/branchwall-server /usr/local/bin/branchwall-server
COPY --from=build /src/LICENSE /src/NOTICE /src/THIRD_PARTY_LICENSES.txt /usr/share/doc/branchwall/
# /data must be writable by the nonroot user (65532) for a fresh named volume.
COPY --from=build --chown=65532:65532 /out/data /data
ENV BRANCHWALL_LISTEN=:8080 \
    BRANCHWALL_DATA=/data
VOLUME ["/data"]
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/usr/local/bin/branchwall-server"]
