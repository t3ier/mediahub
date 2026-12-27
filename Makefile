# Commandes de développement (Linux / CI). Sous Windows, lancer directement les commandes `go`.
VERSION ?= dev
LDFLAGS := -s -w -X main.Version=$(VERSION)

.PHONY: test vet fmt build build-linux mem-check

test:
	go test -count=1 ./...

vet:
	go vet ./...

fmt:
	gofmt -l .

build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o bin/mediahub ./cmd/mediahub

build-linux:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/mediahub_linux_amd64 ./cmd/mediahub

# Lance le binaire 60 s et vérifie que la RAM (VmRSS) reste sous la limite (Mo, défaut 60).
mem-check: build-linux
	bash scripts/memcheck.sh bin/mediahub_linux_amd64 60
