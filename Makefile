.PHONY: build test race check linux-check git-parity benchmark caddy release

build:
	CGO_ENABLED=0 go build -o bin/nakova ./cmd/nakova

test:
	CGO_ENABLED=0 go test ./...

git-parity:
	sh tools/check-git-parity.sh

benchmark:
	sh tools/benchmark-routes.sh

race:
	CGO_ENABLED=1 go test -race ./...

check:
	CGO_ENABLED=0 go vet ./...
	CGO_ENABLED=0 NAKOVA_CHECK_ABI=1 go test ./...

linux-check:
	podman build -t nakova-linux-check -f tools/linux.Containerfile .
	podman run --rm nakova-linux-check

caddy:
	cd caddy && CGO_ENABLED=0 go build -o ../bin/caddy-nakova ./cmd/caddy

release:
	sh tools/release.sh $(VERSION)
