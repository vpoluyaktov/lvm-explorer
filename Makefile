# The tags and CGO_ENABLED=0 are all needed for a static binary.
TAGS := goffi_static,vtui_nogogpu,vtui_noebiten,vtui_nococoa
VERSION ?= dev
GOARCH ?= $(shell go env GOARCH)

build:
	CGO_ENABLED=0 GOARCH=$(GOARCH) go build -trimpath -ldflags '-s -w -X main.version=$(VERSION)' -tags $(TAGS) -o bin/lvm-explorer-$(GOARCH) ./cmd/lvm-explorer

check:
	go test ./...
	go vet ./...
	golangci-lint run ./...

.PHONY: build check
