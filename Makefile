# Branchwall build targets.
#   make build    both binaries for this machine, into bin/
#   make test     go test -race ./...
#   make agents   branchwall-agent for every supported OS/arch, into dist/
#   make server   branchwall-server for linux amd64/arm64, into dist/
#   make dist     agents, server and dist/checksums.txt
#   make verify-reproducible
#                 build dist twice from two copies of the tree and compare sha256
#   make release VERSION=vX.Y.Z
#                 check everything, then create the annotated tag (never pushes)
#   make docker   the server image (deploy/Dockerfile)
#   make tv-sizes [SIZES=fast|all|heavy|every|<names>] [STYLES=<names>] [PART=k/n] [CHROME=<chrome>]
#                 the TV page at screen sizes from 720p to 16K in headless Chromium
#                 (tools/uitest/README.md; needs node and npm ci --prefix tools/uitest).
#                 all (the default) leaves out the heavy runs, 16K and Ledger at 8K;
#                 heavy runs only those (CI: on main and before a release)
#   make settings-preview [SIZES=fast|all|<names>] [CHROME=<chrome>]
#                 the settings page's TV previews at every screen they offer, against
#                 the TV page in a real window of that size (tools/uitest/README.md)
#   make clean
#
# Version, commit and build source live in pkg/buildinfo and are set here
# with -ldflags -X. Every build from this Makefile says Source=self-built;
# only the release workflow passes OFFICIAL=1 (docs/releasing.md).

GO      ?= go
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse HEAD 2>/dev/null)
IMAGE   ?= ghcr.io/branchwall/branchwall
# Release builds use the Go version in go.mod (the release workflow installs
# exactly that); a different toolchain gives different bytes.
GO_MOD_VERSION := $(shell sed -n 's/^go //p' go.mod)

# `override`: SOURCE=official on the command line has no effect; OFFICIAL=1 is
# the one switch, and only .github/workflows/release.yml sets it.
ifeq ($(OFFICIAL),1)
override SOURCE := official
else
override SOURCE := self-built
endif

# VERSION and COMMIT reach the shell only as environment variables, never
# spliced into a recipe's text: a version such as v1.0.0';id;' would
# otherwise run code. `check-vars` also allows only plain characters in them.
export VERSION COMMIT

BUILDINFO := github.com/branchwall/branchwall/pkg/buildinfo
LDFLAGS   := -s -w -buildid= -X $(BUILDINFO).Version=$${VERSION} -X $(BUILDINFO).Commit=$${COMMIT} -X $(BUILDINFO).Source=$(SOURCE)
# Reproducible: no file paths (-trimpath), no VCS stamp (the commit comes from
# -X instead, so a source tarball builds the same bytes), no build ID, no cgo.
GOFLAGS_REL := -trimpath -buildvcs=false -ldflags "$(LDFLAGS)"
# The server also embeds the zoneinfo database (timetzdata), so timezone
# settings validate on hosts and images without /usr/share/zoneinfo.
GOFLAGS_SRV := -trimpath -buildvcs=false -tags timetzdata -ldflags "$(LDFLAGS)"

AGENT_TARGETS  := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64
SERVER_TARGETS := linux/amd64 linux/arm64

.PHONY: all build test vet tv-sizes settings-preview agents server checksums dist licenses check-vars go-version verify-reproducible changelog release docker clean

all: build

build: check-vars
	@mkdir -p bin
	CGO_ENABLED=0 $(GO) build $(GOFLAGS_REL) -o bin/ ./cmd/branchwall-agent
	CGO_ENABLED=0 $(GO) build $(GOFLAGS_SRV) -o bin/ ./cmd/branchwall-server

test:
	$(GO) test -race ./...

vet:
	$(GO) vet ./...

# SIZES and CHROME reach the script as environment variables, never spliced into
# the recipe's text (see check-vars).
export SIZES CHROME
tv-sizes: build
	node tools/uitest/tv-resolutions.js --server bin/branchwall-server --sizes "$${SIZES:-all}" $${STYLES:+--styles "$$STYLES"} $${PART:+--part "$$PART"} $${CHROME:+--chrome "$$CHROME"}
settings-preview: build
	node tools/uitest/settings-preview.js --server bin/branchwall-server --sizes "$${SIZES:-all}" $${CHROME:+--chrome "$$CHROME"}

# VERSION: letters, digits and . _ + - (a tag, `git describe` output or dev).
# COMMIT: empty or a hex commit hash.
check-vars:
	@case "$$VERSION" in ''|*[!0-9A-Za-z._+-]*) echo "error: VERSION may hold only letters, digits and . _ + -" >&2; exit 1 ;; esac
	@case "$$COMMIT" in *[!0-9a-f]*) echo "error: COMMIT must be a hex commit hash" >&2; exit 1 ;; esac

# An official build must use go.mod's Go version; anything else gets a warning,
# since its hashes will not match a release.
go-version:
	@have=$$($(GO) env GOVERSION); want=go$(GO_MOD_VERSION); \
	if [ "$$have" != "$$want" ]; then \
		if [ "$(OFFICIAL)" = 1 ]; then echo "error: building with $$have; official builds need $$want (go.mod)" >&2; exit 1; fi; \
		echo "note: building with $$have; releases use $$want, so hashes will differ from a release (GOTOOLCHAIN=$$want make ... to match)" >&2; \
	fi

# dist/branchwall-agent_<os>_<arch>[.exe]
agents: check-vars go-version
	@mkdir -p dist
	@set -e; for t in $(AGENT_TARGETS); do \
		os=$${t%/*}; arch=$${t#*/}; ext=; [ $$os = windows ] && ext=.exe; \
		echo "agent  $$os/$$arch"; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch $(GO) build $(GOFLAGS_REL) \
			-o dist/branchwall-agent_$${os}_$${arch}$$ext ./cmd/branchwall-agent; \
	done

# dist/branchwall-server_<os>_<arch>. modernc.org/sqlite is pure Go, so no cgo.
server: check-vars go-version
	@mkdir -p dist
	@set -e; for t in $(SERVER_TARGETS); do \
		os=$${t%/*}; arch=$${t#*/}; \
		echo "server $$os/$$arch"; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch $(GO) build $(GOFLAGS_SRV) \
			-o dist/branchwall-server_$${os}_$${arch} ./cmd/branchwall-server; \
	done

# dist/checksums.txt in `sha256sum` format, read by deploy/install-agent.*.
# The release workflow signs it into checksums.txt.sig (tools/sign).
checksums:
	cd dist && rm -f checksums.txt checksums.txt.sig && LC_ALL=C sha256sum branchwall-* > checksums.txt

# The licence texts go next to the binaries: Branchwall's own (LICENSE,
# NOTICE) and those of everything built into them (THIRD_PARTY_LICENSES.txt,
# kept current by `make licenses`; CI checks it).
dist: agents server
	@$(MAKE) --no-print-directory checksums
	cp LICENSE NOTICE THIRD_PARTY_LICENSES.txt dist/

# THIRD_PARTY_LICENSES.txt: rerun after changing dependencies or Go's version.
licenses:
	$(GO) run ./tools/licenses

verify-reproducible:
	@GO="$(GO)" OFFICIAL="$(OFFICIAL)" sh tools/reproducible.sh

# Gathers changelog.d/ into a dated CHANGELOG.md entry for VERSION (DRY=1 to preview).
changelog:
	@[ -n "$(filter command line,$(origin VERSION))" ] || { echo "usage: make changelog VERSION=vX.Y.Z [DRY=1]" >&2; exit 2; }
	$(GO) run ./tools/release changelog $(if $(DRY),-dry-run) "$$VERSION"

# Checks the tree, version, tests, CHANGELOG.md and changelog.d/, then tags. Never pushes.
release:
	@[ -n "$(filter command line,$(origin VERSION))" ] || { echo "usage: make release VERSION=vX.Y.Z" >&2; exit 2; }
	$(GO) run ./tools/release tag "$$VERSION"

# A local image is always self-built; the release workflow builds its own with SOURCE=official.
docker: check-vars
	docker build -f deploy/Dockerfile --build-arg VERSION="$$VERSION" --build-arg COMMIT="$$COMMIT" -t "$(IMAGE):$$VERSION" -t $(IMAGE):latest .

clean:
	rm -rf bin dist
