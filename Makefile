.PHONY: build test lint clean

BINARY   := macdiag
BUILD_DIR := bin

build:
go build -o $(BUILD_DIR)/$(BINARY) ./cmd/macdiag

test:
go test ./...

lint:
go vet ./...

clean:
rm -rf $(BUILD_DIR)

.DEFAULT_GOAL := build
