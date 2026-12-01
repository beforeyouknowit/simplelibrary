.PHONY: fmt vet build test lint clean

# Go targets (run from backend/)
fmt:
	go fmt ./...

vet: fmt
	go vet ./...

build: vet
	CGO_ENABLED=1 go build -o simplelibrary .

test: vet
	go test ./...

lint:
	golangci-lint run

# Clean build artifacts
clean:
	rm -f simplelibrary
	rm -rf webui/*
