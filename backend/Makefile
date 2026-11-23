.PHONY: fmt vet build test clean frontend-dev frontend-build dev

# Go targets
fmt:
	cd backend && go fmt ./...

vet: fmt
	cd backend && go vet ./...

build: vet
	cd backend && CGO_ENABLED=1 go build -o simplelibrary .

test: vet
	cd backend && go test ./...

# BDD / Godog targets
godog-dryrun:
	cd features && godog --dryrun

godog-run:
	cd features && godog --format=pretty

# Frontend targets (Svelte + Vite)
frontend-dev:
	cd frontend && npm run dev

frontend-build:
	cd frontend && npm run build

# Full development setup
dev: frontend-dev

# Docker targets
docker-build: frontend-build
	docker build -t simplelibrary .

docker-up: docker-build
	docker compose up --build

docker-down:
	docker compose down

# Clean build artifacts
clean:
	rm -f backend/simplelibrary
	cd frontend && rm -rf node_modules dist
	cd backend && rm -rf webui/*
