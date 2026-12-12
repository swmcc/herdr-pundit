VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -X main.version=$(VERSION)

.DEFAULT_GOAL := build

.PHONY: setup tools build test fuzz golden check link unlink hooks clean

# Pinned so `make check` and CI run the same versions. CI installs them with `make tools`.
STATICCHECK_VERSION := v0.8.2
GOVULNCHECK_VERSION := v1.9.0

# One time setup: the tools `make check` needs, plus the git hooks.
setup: tools hooks

# The tools `make check` needs, built with the toolchain go.mod pins.
tools:
	go install honnef.co/go/tools/cmd/staticcheck@$(STATICCHECK_VERSION)
	go install golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION)

# Build bin/pundit, the binary herdr calls.
build:
	@mkdir -p bin
	go build -trimpath -ldflags "$(LDFLAGS)" -o bin/pundit ./cmd/pundit

test:
	go test -race ./...

# Fuzz the reply rules for a while. CI runs the seed corpus as part of `go test`.
fuzz:
	go test ./internal/engine -run '^$$' -fuzz FuzzReplyRules -fuzztime 60s

# Regenerate the prompt golden files. Read the diff before committing it.
golden:
	go test ./internal/engine -update

# Everything that must pass before a push.
check:
	@.claude/scripts/pre-push.sh

# Build and link into your local herdr. Linking doesn't run build steps, hence the build.
link: build
	herdr plugin link "$(CURDIR)"

unlink:
	herdr plugin unlink swmcc.pundit

# Run the checks for everyone who commits here, whichever tool they use.
hooks:
	@git config core.hooksPath .claude/git-hooks
	@echo "git hooks installed from .claude/git-hooks"

clean:
	rm -rf bin
