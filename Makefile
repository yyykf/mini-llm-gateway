.PHONY: run test vet lint build

run:
	go run ./cmd/gateway

test:
	go test ./...

vet:
	go vet ./...

lint:
	golangci-lint run

build:
	go build -o bin/gateway ./cmd/gateway
