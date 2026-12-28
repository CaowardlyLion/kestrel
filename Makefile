.PHONY: build build-web build-go test dev clean

build-web:
	cd web && npm run build

build-go:
	go build -o bin/kestrel ./cmd/kestrel

build: build-web build-go

test:
	go test -race ./...

dev:
	KESTREL_NO_AUTH=1 go run ./cmd/kestrel serve

clean:
	rm -rf bin/ web/dist/*
