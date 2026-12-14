MASTER ?= 0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
export AIGW_MASTER_KEY ?= $(MASTER)
export AIGW_COOKIE_SECRET ?= dev-cookie-secret-change-me

.PHONY: build test run seed mock bench web tidy deps docs-check detect

build: web
	mkdir -p bin
	go build -o bin/gateway ./cmd/gateway
	go build -o bin/mockupstream ./cmd/mockupstream
	go build -o bin/seed ./cmd/seed
	go build -o bin/bench ./cmd/bench

web:
	cd web && npm install && npm run build
	rm -rf internal/webui/dist
	mkdir -p internal/webui/dist
	cp -R web/dist/. internal/webui/dist/

docs-check:
	go run ./cmd/docscheck

test: docs-check
	sh scripts/detect-deps_test.sh
	sh scripts/ensure-redis_test.sh
	sh scripts/load_env_test.sh
	go test ./...

detect:
	scripts/detect-deps.sh

run:
	scripts/serve.sh

seed:
	go run ./cmd/seed -config config.yaml

mock:
	go run ./cmd/mockupstream -addr :9090

bench:
	go run ./cmd/bench -url http://127.0.0.1:8080 -env dev/demo.env

deps:
	docker compose up -d

tidy:
	go mod tidy
