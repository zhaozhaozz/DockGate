VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

.PHONY: all web server dev test smoke docker clean

all: web server

web:                      ## build the React UI and embed it
	cd web && npm ci --no-audit --no-fund && npm run build
	rm -rf internal/webembed/dist && cp -r web/dist internal/webembed/dist

server:                   ## build dockgate + dockai binaries into bin/
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o bin/dockgate ./cmd/dockgate
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o bin/dockai ./cmd/dockai

dev:                      ## run the API on :8080 (UI: cd web && npm run dev)
	DOCKGATE_DATA_DIR=./data DOCKGATE_LOG_LEVEL=debug go run ./cmd/dockgate

test:
	go vet ./... && go test ./...

docker:
	docker build --build-arg VERSION=$(VERSION) -t dockgate:latest .

clean:
	rm -rf bin web/dist internal/webembed/dist
