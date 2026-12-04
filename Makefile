APP_NAME := server
CMD_PATH := ./cmd/server

.PHONY: build run test vet tidy docker-build up down logs clean

build:
	go build -ldflags="-s -w" -o bin/$(APP_NAME) $(CMD_PATH)

run:
	go run $(CMD_PATH)

test:
	go test -v -race ./...

vet:
	go vet ./...

tidy:
	go mod tidy

docker-build:
	docker build -t telegram-summarizer:latest .

up:
	docker compose up -d --build

down:
	docker compose down

logs:
	docker compose logs -f

clean:
	rm -rf bin/ coverage.out
