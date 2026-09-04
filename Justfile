set shell := ["bash", "-cu"]
set positional-arguments := true

BINARY := "macdiag"
BUILD_DIR := "bin"
CMD_PATH := "./cmd/macdiag"

cyan := '\033[36m'
green := '\033[32m'
yellow := '\033[33m'
red := '\033[31m'
reset := '\033[0m'

_default:
    @printf '%b%s%b\n' "{{cyan}}" "macdiag tasks" "{{reset}}"
    @just --list

# Build the application.
build:
    @mkdir -p "{{BUILD_DIR}}"
    @printf '%b[build]%b Compiling %s...\n' "{{cyan}}" "{{reset}}" "{{BINARY}}"
    go build -o "{{BUILD_DIR}}/{{BINARY}}" "{{CMD_PATH}}"
    @printf '%b[build]%b Ready: %s\n' "{{green}}" "{{reset}}" "{{BUILD_DIR}}/{{BINARY}}"

# Run the CLI with optional arguments.
run *ARGS="--help":
    @just build
    @printf '%b[run]%b Executing: ./bin/macdiag %s\n' "{{cyan}}" "{{reset}}" "{{ARGS}}"
    ./{{BUILD_DIR}}/{{BINARY}} {{ARGS}}

# Run the Go test suite.
test:
    @printf '%b[test]%b Running Go tests...\n' "{{cyan}}" "{{reset}}"
    go test ./...
    @printf '%b[test]%b All tests passed.\n' "{{green}}" "{{reset}}"

# Run static checks.
lint:
    @printf '%b[lint]%b Running go vet...\n' "{{cyan}}" "{{reset}}"
    go vet ./...
    @printf '%b[lint]%b Static checks passed.\n' "{{green}}" "{{reset}}"

# Format Go sources.
fmt:
    @printf '%b[fmt]%b Formatting Go sources...\n' "{{cyan}}" "{{reset}}"
    gofmt -w .
    @printf '%b[fmt]%b Formatting complete.\n' "{{green}}" "{{reset}}"

# Run the recommended local verification flow.
check: fmt test lint
    @printf '%b[check]%b Project checks complete.\n' "{{green}}" "{{reset}}"

# CI-style validation.
ci: clean build test lint
    @printf '%b[ci]%b CI checks successful.\n' "{{green}}" "{{reset}}"

# Launch the live terminal dashboard.
live *ARGS="":
    @just build
    @printf '%b[live]%b Starting live monitor...\n' "{{yellow}}" "{{reset}}"
    ./{{BUILD_DIR}}/{{BINARY}} live {{ARGS}}

# Capture a single snapshot.
snapshot *ARGS="":
    @just build
    @printf '%b[snapshot]%b Capturing snapshot...\n' "{{yellow}}" "{{reset}}"
    ./{{BUILD_DIR}}/{{BINARY}} snapshot {{ARGS}}

# Record a timed diagnostic session.
record *ARGS="--duration 2m --interval 5s":
    @just build
    @printf '%b[record]%b Recording session...\n' "{{yellow}}" "{{reset}}"
    ./{{BUILD_DIR}}/{{BINARY}} record {{ARGS}}

# Export sessions to Markdown or JSON.
export *ARGS="":
    @just build
    @printf '%b[export]%b Exporting session...\n' "{{yellow}}" "{{reset}}"
    ./{{BUILD_DIR}}/{{BINARY}} export {{ARGS}}

# Build the binary and install it into the system PATH.
install:
    @just build
    @printf '%b[install]%b Installing macdiag to the system PATH...\n' "{{yellow}}" "{{reset}}"
    ./{{BUILD_DIR}}/{{BINARY}} install

# Remove generated build artifacts.
clean:
    @printf '%b[clean]%b Cleaning build artifacts...\n' "{{yellow}}" "{{reset}}"
    rm -rf "{{BUILD_DIR}}"
    @printf '%b[clean]%b Build artifacts removed.\n' "{{green}}" "{{reset}}"

# Show the CLI help.
help:
    @printf '%b[help]%b Showing CLI help...\n' "{{cyan}}" "{{reset}}"
    ./{{BUILD_DIR}}/{{BINARY}} --help || go run "{{CMD_PATH}}" --help

# Convenience alias for the most common full verification workflow.
all: check
