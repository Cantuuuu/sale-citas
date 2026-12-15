SHELL := bash
export MODULE_ID := $(shell sed -n 's/.*"id": *"\([a-z]*\)".*/\1/p' sale.module.json)
COMPOSE := docker compose -f dev/compose.yaml
ENV := . dev/env.sh &&
PLANTILLA := https://github.com/sale-mx/sale-modulo
SALE ?= $(shell sed -n 's/^SALE_CORE_URL=//p' kit/produccion.env)
SKILLS := sale-viabilidad dev-spec dev-feature dev-review dev-debug dev-pr dev-address-pr-feedback dev-sync-skills

.PHONY: dev sale run check test e2e conforme audit registro alta logs kit contrato stop

dev: sale run ## Levanta todo. Tablero: http://localhost:8780

sale: # SALE compilado y la base, sin el módulo
	@$(COMPOSE) pull --quiet || echo "No se pudo actualizar SALE: sigo con el que ya está descargado."
	@$(COMPOSE) up -d
	@echo "Tablero de SALE: http://localhost:8780"

run: # Solo el módulo. Ctrl+C y otra vez para ver tus cambios
	@$(COMPOSE) up -d --wait postgres
	@$(ENV) go run ./cmd/server migrate && go run ./cmd/server

check: ## Formato y errores comunes
	@test -z "$$(gofmt -l .)" || { gofmt -l .; exit 1; }
	go vet ./...
	cd e2e && pnpm check

test: ## Pruebas del servidor
	@$(COMPOSE) up -d --wait postgres
	$(ENV) go test -race ./...

conforme: ## Revisa por red que cumplas el contrato. Necesita make dev corriendo
	@$(COMPOSE) exec -T sale /saledev conforme

e2e: sale ## Paga en un navegador, con el banco simulado
	cd e2e && pnpm test

audit: ## Vulnerabilidades conocidas en dependencias
	go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...
	cd e2e && pnpm audit

registro: ## Registra tu módulo publicado: make registro DIRECCION=<la de tu módulo>
	@test -n "$(SALE)" -a -n "$(DIRECCION)" || { echo "Uso: make registro DIRECCION=https://tu-modulo.mx"; exit 1; }
	@read -rsp "Llave que te dio SALE: " llave && echo && \
		curl -sS --fail-with-body --json "{\"key\":\"$$llave\",\"address\":\"$(DIRECCION)\"}" "$(SALE)/modules/v1/registrations" && echo && \
		echo "Guarda el secreto en tu servidor como SALE_MODULE_SECRET: no se vuelve a ver."

alta: # Nombre anterior de registro; se quitará
	@echo "make alta ahora se llama make registro." >&2
	@$(MAKE) --no-print-directory registro

kit: ## Trae la última versión de kit/ y de sus skills. Lo tuyo no se toca
	git fetch --quiet --depth 1 $(PLANTILLA) main
	git restore --source=FETCH_HEAD -- kit $(SKILLS:%=.claude/skills/%)

contrato: # Solo en la plantilla oficial: el contrato que viene dentro de SALE compilado
	container=$$(docker create $${SALE_DEV_IMAGE:-ghcr.io/sale-mx/sale-dev:latest}) && docker cp --quiet "$$container:/contract/." kit/contract

logs: ## Lo que dice SALE
	$(COMPOSE) logs sale

stop: ## Apaga SALE y olvida los datos de prueba
	$(COMPOSE) down -v
