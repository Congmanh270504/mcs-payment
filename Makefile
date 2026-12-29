# Database migrations. Pick another service with SERVICE=auth, for example.
SERVICE ?= wallet
DB_URL  ?= postgres://payments:payments@localhost:5432/$(SERVICE)?sslmode=disable
MIGRATE := migrate -path db/$(SERVICE)/migrations -database "$(DB_URL)"

.PHONY: migrate-up migrate-down migrate-version migrate-new migrate-froce

migrate-up:
	@$(MIGRATE) up

migrate-down:
	@$(MIGRATE) down 1

migrate-version:
	@$(MIGRATE) version

migrate-new:
	migrate create -ext sql -dir db/$(SERVICE)/migrations -seq $(name)

migrate-froce:
	@$(MIGRATE) force $(v)

.PHONY: generate test query

# Regenerate the Go code for every service's SQL queries.
generate:
	@sqlc generate
	@buf lint
	@buf generate

# Integration tests use the local Docker Postgres. Without this URL they skip.
WALLET_TEST_DATABASE_URL ?= postgres://payments:payments@localhost:5432/wallet?sslmode=disable
AUTH_TEST_DATABASE_URL ?= postgres://payments:payments@localhost:5432/auth?sslmode=disable
REDIS_TEST_URL ?= redis://localhost:6379/1
export WALLET_TEST_DATABASE_URL AUTH_TEST_DATABASE_URL REDIS_TEST_URL

PKGS ?= ./...

test:
	@go test -count=1 $(TESTFLAGS) $(PKGS)

DB ?= wallet
query:
	@docker compose exec -T postgres psql -U payments -d "$(DB)" -c "$(q)"

.PHONY: run-wallet run-auth run-gateway keys

# Run the wallet service against the local database, stamped with a git version.
VERSION ?= $(shell git describe --always --dirty)

ifeq ($(OS),Windows_NT)
	WALLET_BIN := bin/wallet.exe
	RUN_WALLET := bin\wallet.exe
	AUTH_BIN := bin/auth.exe
	RUN_AUTH := bin\auth.exe
	GATEWAY_BIN := bin/gateway.exe
	RUN_GATEWAY := bin\gateway.exe
else
	WALLET_BIN := bin/wallet
	RUN_WALLET := ./bin/wallet
	AUTH_BIN := bin/auth
	RUN_AUTH := ./bin/auth
	GATEWAY_BIN := bin/gateway
	RUN_GATEWAY := ./bin/gateway
endif

run-wallet: export WALLET_DATABASE_URL ?= $(DB_URL)
run-wallet: export WALLET_AUTH_PUBLIC_KEY_FILE ?= secrets/auth_ed25519.pub.pem
run-wallet:
	@go build -ldflags "-X main.version=$(VERSION)" -o $(WALLET_BIN) ./cmd/wallet
	@$(RUN_WALLET)

run-auth: export AUTH_DATABASE_URL ?= postgres://payments:payments@localhost:5432/auth?sslmode=disable
run-auth: export AUTH_PRIVATE_KEY_FILE ?= secrets/auth_ed25519.pem
run-auth:
	@go build -ldflags "-X main.version=$(VERSION)" -o $(AUTH_BIN) ./cmd/auth
	@$(RUN_AUTH)

# The public API on port 8080, in front of the other two.
run-gateway: export GATEWAY_AUTH_PUBLIC_KEY_FILE=secrets/auth_ed25519.pub.pem
run-gateway:
	@go build -ldflags "-X main.version=$(VERSION)" -o $(GATEWAY_BIN) ./cmd/gateway
	@$(RUN_GATEWAY)

	
# A new Ed25519 key pair for signing access tokens, readable only by you. The
# auth service gets the private key, every other service the public one.
ifeq ($(OS),Windows_NT)
keys:
	@powershell -NoProfile -Command "New-Item -ItemType Directory -Force -Path secrets | Out-Null; if (Test-Path 'secrets/auth_ed25519.pem') { Write-Host 'secrets/auth_ed25519.pem exists, keeping it'; exit 1 }; $$openssl = Get-Command openssl -ErrorAction SilentlyContinue | Select-Object -ExpandProperty Source; if (-not $$openssl) { $$git = Get-Command git -ErrorAction SilentlyContinue | Select-Object -ExpandProperty Source; if ($$git) { $$gitRoot = Split-Path (Split-Path $$git); $$openssl = @(\"$$gitRoot\mingw64\bin\openssl.exe\", \"$$gitRoot\usr\bin\openssl.exe\") | Where-Object { Test-Path $$_ } | Select-Object -First 1 } }; if (-not $$openssl) { Write-Error 'openssl not found in PATH or Git for Windows'; exit 1 }; & $$openssl genpkey -algorithm ed25519 -out secrets/auth_ed25519.pem; if ($$LASTEXITCODE -ne 0) { exit $$LASTEXITCODE }; & $$openssl pkey -in secrets/auth_ed25519.pem -pubout -out secrets/auth_ed25519.pub.pem; if ($$LASTEXITCODE -ne 0) { exit $$LASTEXITCODE }; Get-ChildItem secrets"
else
keys:
	@mkdir -p secrets
	@test ! -e secrets/auth_ed25519.pem || (echo "secrets/auth_ed25519.pem exists, keeping it" && exit 1)
	@umask 077 && openssl genpkey -algorithm ed25519 -out secrets/auth_ed25519.pem
	@openssl pkey -in secrets/auth_ed25519.pem -pubout -out secrets/auth_ed25519.pub.pem
	@ls -l secrets
endif
