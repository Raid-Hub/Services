SHELL := /bin/bash

.PHONY: seed tools migrate compose env rebuild-apps rebuild-app recreate-apps recreate-app atlas hermes iris zeus apps config sync-dashboards infra
# Go Binaries (optional - for production tool binaries)
GO_BUILD = go build
BIN_DIR = ./bin/
TOOLS_DIR = ./tools/

default: tools atlas hermes iris zeus


tools:
	mkdir -p $(BIN_DIR)
	$(GO_BUILD) -o $(BIN_DIR) $(TOOLS_DIR)...

# Docker Services
DOCKER_COMPOSE = docker compose -f docker-compose.yml --env-file ./.env

# Datastore migrations, compose services, crontab and seed data live in the infra repo
RAIDHUB_INFRA_DIR ?= ../infra
export RAIDHUB_INFRA_DIR
POSTGRES_URL ?= postgres://$${POSTGRES_USER:-dev}:$${POSTGRES_PASSWORD:-password}@localhost:$${POSTGRES_PORT:-5432}/$${POSTGRES_DB:-raidhub}?sslmode=disable
CLICKHOUSE_URL ?= clickhouse://default:@localhost:$${CLICKHOUSE_PORT:-9000}/default

# Development Commands (Recommended)
dev:
	@echo "Starting RaidHub-Services development environment..."
	@echo "This provides hot reload, service orchestration, and monitoring"
	@echo "Access Tilt UI at: http://localhost:10350"
	@echo "Press Ctrl+C to stop"
	tilt up

up:
	$(DOCKER_COMPOSE) up -d

down:
	$(DOCKER_COMPOSE) down

restart:
	$(DOCKER_COMPOSE) restart

stop:
	$(DOCKER_COMPOSE) stop

ps:
	$(DOCKER_COMPOSE) ps

infra:
	$(DOCKER_COMPOSE) up -d postgres rabbitmq clickhouse prometheus loki promtail grafana

apps-dev:
	$(DOCKER_COMPOSE) build hermes atlas iris zeus
	$(DOCKER_COMPOSE) up -d --force-recreate hermes atlas iris zeus

atlas-dev:
	$(DOCKER_COMPOSE) build atlas
	$(DOCKER_COMPOSE) up -d --force-recreate atlas

atlas:
	go build -o ./bin/atlas ./apps/atlas/

hermes-dev:
	$(DOCKER_COMPOSE) build hermes
	$(DOCKER_COMPOSE) up -d --force-recreate hermes

hermes:
	go build -o ./bin/hermes ./apps/hermes/

iris-dev:
	$(DOCKER_COMPOSE) build iris
	$(DOCKER_COMPOSE) up -d --force-recreate iris

iris:
	go build -o ./bin/iris ./apps/iris/

zeus-dev:
	$(DOCKER_COMPOSE) build zeus
	$(DOCKER_COMPOSE) up -d --force-recreate zeus

zeus:
	go build -o ./bin/zeus ./apps/zeus/

cron-dev:
	$(DOCKER_COMPOSE) build cron
	$(DOCKER_COMPOSE) up -d --force-recreate cron

cron:
	crontab $(RAIDHUB_INFRA_DIR)/cron/jobs.crontab

# Database management
migrate: migrate-postgres migrate-clickhouse
	@echo "✓ All migrations complete"

migrate-%:
	@case "$*" in \
		postgres) \
			echo "Running PostgreSQL migrations..."; \
			goose -dir $(RAIDHUB_INFRA_DIR)/datastores/postgres/migrations postgres "$(POSTGRES_URL)" up; \
			;; \
		clickhouse) \
			echo "Running ClickHouse migrations..."; \
			goose -dir $(RAIDHUB_INFRA_DIR)/datastores/clickhouse/migrations clickhouse "$(CLICKHOUSE_URL)" up; \
			;; \
		*) \
			echo "Unknown database: $*"; \
			echo "Available options: postgres, clickhouse"; \
			exit 1; \
			;; \
	esac


seed:
	SEEDS_DIR=$(RAIDHUB_INFRA_DIR)/datastores/postgres/seeds go run ./tools/seed/


config:
	@echo "✅ Configuration files are now static - no generation needed"

# Sync Grafana dashboards from UI back to the infra repo
sync-dashboards:
	@echo "📥 Syncing Grafana dashboards..."
	@$(RAIDHUB_INFRA_DIR)/observability/grafana/sync-dashboards.sh

# Environment file management
env:
	@if [ ! -f .env ]; then \
		echo "📝 Creating .env file from example.env..."; \
		cp example.env .env; \
		echo "✅ .env file created"; \
	else \
		echo "✅ .env file already exists"; \
	fi
	@if [ -f example.env ] && [ -f .env ]; then \
		missing_keys=(); \
		missing_values=(); \
		added_count=0; \
		while IFS='=' read -r key value || [ -n "$$key" ]; do \
			key=$$(echo "$$key" | xargs); \
			[[ "$$key" =~ ^# ]] && continue; \
			[[ -z "$$key" ]] && continue; \
			value=$${value%$$'\r'}; \
			value=$$(echo "$$value" | xargs); \
			if [ -z "$$value" ]; then \
				continue; \
			fi; \
			grep_result=$$(grep "^$$key=" .env 2>/dev/null || echo ""); \
			if [ -z "$$grep_result" ]; then \
				missing_keys+=("$$key"); \
				missing_values+=("$$key=$$value"); \
				added_count=$$((added_count + 1)); \
			fi; \
		done < example.env; \
		if [ $${#missing_keys[@]} -gt 0 ]; then \
			echo "" >> .env; \
			echo "# Keys automatically added by make env on $$(date)" >> .env; \
			for entry in "$${missing_values[@]}"; do \
				echo "$$entry" >> .env; \
			done; \
			echo "📝 Added $$added_count missing key(s) to .env"; \
			for key in "$${missing_keys[@]}"; do \
				echo "   + $$key"; \
			done; \
		else \
			echo "✅ All keys from example.env are present in .env"; \
		fi; \
	fi

clean:
	$(DOCKER_COMPOSE) down
	rm -rf $(BIN_DIR) volumes/ logs/ .raidhub/