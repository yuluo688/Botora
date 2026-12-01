.PHONY: dev-backend dev-web build test test-e2e vet typecheck web-test check clean

CGO_ENABLED ?= $(if $(filter Darwin,$(shell uname -s)),1,0)
ifeq ($(shell uname -s),Darwin)
export MACOSX_DEPLOYMENT_TARGET ?= 12.0
endif

dev-backend:
	go run ./cmd/botora serve -config deploy/botora.source-dev.example.json

dev-web:
	npm --prefix web run dev

typecheck:
	npm --prefix web run typecheck

web-test:
	npm --prefix web test

build-web:
	npm --prefix web run build

build: build-web
	mkdir -p bin
	CGO_ENABLED=$(CGO_ENABLED) go build -trimpath -ldflags="-s -w" -o bin/botora ./cmd/botora
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/rainprobe ./cmd/rainprobe

test:
	npm --prefix web test
	go test ./...

test-e2e:
	BOTORA_E2E=1 BOTORA_LOGIN_E2E=1 go test -p 1 ./internal/browser ./tests/e2e -v -count=1

vet:
	go vet ./...

check: typecheck web-test build-web test vet
