# cloudipam developer tasks. Run `make` or `make help` for the list.
#
# Integrations, one section each:
#   Local dev (Docker Compose)  make dev (PostgreSQL in Docker, ipamd with `go run`)
#                               or make up (the whole stack in Docker)
#   K3s (Helm)                  make k3s-up deploys the chart to Rancher Desktop's K3s
# The local ones listen on :8080, so run one at a time.
#
# Works with the GNU Make 3.81 that ships with macOS.

SHELL := /bin/bash

# Container engine: nerdctl when installed (e.g. Rancher Desktop with
# containerd), otherwise Docker. Override with CONTAINER=docker|nerdctl.
CONTAINER ?= $(shell command -v nerdctl >/dev/null 2>&1 && echo nerdctl || echo docker)
# nerdctl on Rancher Desktop runs in a VM through sudo, which drops the shell
# environment: pass the project name as -p and the variables (plus .env) in a file.
COMPOSE   ?= $(CONTAINER) compose$(if $(COMPOSE_PROJECT_NAME), -p $(COMPOSE_PROJECT_NAME))$(if $(filter nerdctl,$(CONTAINER)), --env-file $(compose_env))
export COMPOSE
# The database plus real Elasticsearch, Splunk and Alertmanager for test-integrations.
COMPOSE_IT = $(COMPOSE) -f docker-compose.yml -f docker-compose.integrations.yml
IT_SERVICES = it-elastic it-splunk it-alertmanager
export IPAM_IT_ELASTIC_PORT IPAM_IT_SPLUNK_HEC_PORT IPAM_IT_SPLUNK_MGMT_PORT IPAM_IT_ALERTMANAGER_PORT IPAM_IT_SPLUNK_PASSWORD
GO      ?= go
CHART   := deploy/helm/cloudipam
KUBECONFORM := github.com/yannh/kubeconform/cmd/kubeconform@v0.8.0
HELM_SCHEMA := github.com/losisin/helm-values-schema-json/v2@v2.6.1
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

# Shared with docker-compose.yml, so the native server and the stack agree.
IPAM_DB_PASSWORD    ?= ipam
IPAM_DB_PORT        ?= 5432
IPAM_ADMIN_EMAIL    ?= admin@cloudipam.local
IPAM_ADMIN_PASSWORD ?= change-me-on-first-login
IPAM_HTTP_PORT      ?= 8080
IPAM_VERSION        ?= $(VERSION)
export IPAM_DB_PASSWORD IPAM_DB_PORT IPAM_ADMIN_EMAIL IPAM_ADMIN_PASSWORD
export IPAM_HTTP_PORT IPAM_VERSION

# Every variable the compose files read. Only set ones are written, so they
# override .env without blanking it.
COMPOSE_VARS := IPAM_DB_PASSWORD IPAM_DB_PORT IPAM_ADMIN_EMAIL IPAM_ADMIN_PASSWORD \
	IPAM_HTTP_PORT IPAM_VERSION \
	IPAM_OIDC_GOOGLE_SECRET IPAM_OIDC_ENTRA_SECRET IPAM_METRICS_TOKEN IPAM_MFA_KEY \
	IPAM_LOG_EXPORT_ELASTIC_API_KEY IPAM_LOG_EXPORT_SPLUNK_TOKEN \
	IPAM_IT_ELASTIC_PORT IPAM_IT_SPLUNK_HEC_PORT IPAM_IT_SPLUNK_MGMT_PORT IPAM_IT_ALERTMANAGER_PORT IPAM_IT_SPLUNK_PASSWORD
# shortcut: a value containing a single quote breaks the file; fine for local dev.
compose_env = $(shell f=.env.$(or $(COMPOSE_PROJECT_NAME),cloudipam).compose; umask 077; \
	{ cat .env 2>/dev/null; echo; printf '%s\n' $(foreach v,$(COMPOSE_VARS),$(if $($(v)),'$(v)=$($(v))')); } > $$f; echo $$f)

DB_URL  := postgres://ipam:$(IPAM_DB_PASSWORD)@127.0.0.1:$(IPAM_DB_PORT)/ipam?sslmode=disable
PSQL_DB := $(COMPOSE) exec -T db psql -v ON_ERROR_STOP=1 -U ipam
SQL_TEST_DB := ipam_sqltest

.DEFAULT_GOAL := help

##@ Help

.PHONY: help
help: ## Show this list
	@awk 'BEGIN {FS = ":.*## "} \
		/^##@/ {printf "\n\033[1m%s\033[0m\n", substr($$0, 5)} \
		/^[a-zA-Z0-9_-]+:.*## / {printf "  \033[36m%-14s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)
	@echo

##@ Build

.PHONY: build
build: bin/ipamd ## Build bin/ipamd (version from git describe)

.PHONY: bin/ipamd
bin/ipamd:
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o $@ ./cmd/ipamd

.PHONY: build-cli
build-cli: bin/ipamctl ## Build bin/ipamctl (the command-line client)

.PHONY: bin/ipamctl
bin/ipamctl:
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o $@ ./cmd/ipamctl

.PHONY: bin/fakeidp
bin/fakeidp:
	$(GO) build -o $@ ./test/fakeidp

.PHONY: image
image: ## Build the Docker image cloudipam:<git describe>
	$(CONTAINER) build --build-arg VERSION=$(VERSION) -t cloudipam:$(VERSION) .

.PHONY: clean
clean: ## Remove build output
	rm -rf bin dist

##@ Local dev (Docker Compose)

.PHONY: dev
dev: db-up run ## Start PostgreSQL in Docker, then ipamd natively on :8080

.PHONY: run
run: ## Run ipamd natively against the Docker database (needs db-up)
	IPAM_DATABASE_URL='$(DB_URL)' \
	IPAM_LOG_LEVEL=$${IPAM_LOG_LEVEL:-debug} \
	IPAM_BOOTSTRAP_ADMIN_EMAIL='$(IPAM_ADMIN_EMAIL)' \
	IPAM_BOOTSTRAP_ADMIN_PASSWORD='$(IPAM_ADMIN_PASSWORD)' \
	$(GO) run -ldflags="-X main.version=$(VERSION)" ./cmd/ipamd

.PHONY: up
up: ## Build and start the full stack in Docker (http://localhost:8080)
	$(COMPOSE) up --build -d
	@$(MAKE) --no-print-directory wait-http URL=http://127.0.0.1:$(IPAM_HTTP_PORT)/readyz

.PHONY: down
down: ## Stop all containers (keeps the database volume)
	$(COMPOSE) down

.PHONY: logs
logs: ## Follow container logs
	$(COMPOSE) logs -f

.PHONY: ps
ps: ## Show container status
	$(COMPOSE) ps

.PHONY: seed
seed: ## Load the demo estate and users into the running server
	IPAM_ADMIN_PASSWORD='$(IPAM_ADMIN_PASSWORD)' ./scripts/seed-demo.sh

.PHONY: db-up
db-up: ## Start only PostgreSQL, published on 127.0.0.1:5432 (IPAM_DB_PORT)
	$(COMPOSE) up -d db
	@printf 'waiting for PostgreSQL'; for i in $$(seq 60); do \
		if $(COMPOSE) exec -T db pg_isready -q -U ipam -d ipam 2>/dev/null; then echo ' ready'; exit 0; fi; \
		printf .; sleep 1; \
	done; echo ' timed out'; exit 1

.PHONY: wait-http
wait-http:
	@printf 'waiting for $(URL)'; for i in $$(seq 90); do \
		if curl -fsS -o /dev/null '$(URL)' 2>/dev/null; then echo ' ready'; exit 0; fi; \
		printf .; sleep 1; \
	done; echo ' timed out'; exit 1

.PHONY: db-shell
db-shell: ## Open psql in the database container
	$(COMPOSE) exec db psql -U ipam -d ipam

.PHONY: migrate
migrate: ## Apply pending migrations to the Docker database
	IPAM_DATABASE_URL='$(DB_URL)' $(GO) run ./cmd/ipamd migrate

.PHONY: db-reset
db-reset: ## Delete the database volume and start an empty PostgreSQL
	$(COMPOSE) down -v
	$(MAKE) db-up

##@ K3s (Helm, Rancher Desktop)

.PHONY: k3s-up
k3s-up: ## Deploy the chart to K3s behind its Traefik Gateway, load the demo data, smoke-test it (stays up)
	CONTAINER=$(CONTAINER) ./scripts/helm-k3s.sh up

.PHONY: k3s-down
k3s-down: ## Remove the K3s release and its namespace
	./scripts/helm-k3s.sh down

##@ Quality

.PHONY: fmt
fmt: ## Format Go code
	gofmt -w cmd internal test

.PHONY: fmt-check
fmt-check: ## Fail if any Go file is not gofmt-formatted
	@out=$$(gofmt -l cmd internal test); \
	if [ -n "$$out" ]; then echo "not gofmt-formatted:"; echo "$$out"; exit 1; fi

.PHONY: vet
vet: ## Run go vet
	$(GO) vet ./...

.PHONY: check
check: fmt-check vet test ## fmt-check, vet and unit tests

##@ Lint

# Pinned versions, installed by lint-install (CI). Locally, install the same
# versions yourself (for example with Homebrew) so results match.
ACTIONLINT_VERSION            := v1.7.12
GOLANGCI_LINT_VERSION         := v2.15.0
EDITORCONFIG_CHECKER_VERSION  := v4.0.2
HADOLINT_VERSION              := v2.15.1
MARKDOWNLINT_CLI2_VERSION     := 0.24.2
SPECTRAL_VERSION              := 6.17.1
COMMITLINT_VERSION            := 21.2.4
GOVULNCHECK_VERSION           := v1.11.0
COMMITLINT_FROM ?= origin/main
COMMITLINT_TO   ?= HEAD

# Preflight: checks that every linter is installed and prints how to install
# the missing ones. It installs nothing itself, so your machine changes only
# when you run the install command. CI uses lint-install instead.
.PHONY: lint-tools
lint-tools: ## Check the linters are installed; print how to install missing ones
	@missing=0; \
	need() { command -v "$$1" >/dev/null 2>&1 || { echo "missing: $$1  ->  $$2"; missing=1; }; }; \
	need actionlint 'brew install actionlint'; \
	need golangci-lint 'brew install golangci-lint'; \
	need hadolint 'brew install hadolint'; \
	need yamllint 'brew install yamllint'; \
	need shellcheck 'brew install shellcheck'; \
	need editorconfig-checker 'brew install editorconfig-checker'; \
	need markdownlint-cli2 'npm install -g markdownlint-cli2@$(MARKDOWNLINT_CLI2_VERSION)'; \
	need spectral 'npm install -g @stoplight/spectral-cli@$(SPECTRAL_VERSION)'; \
	need commitlint 'npm install -g @commitlint/cli@$(COMMITLINT_VERSION) @commitlint/config-conventional@$(COMMITLINT_VERSION)'; \
	if [ $$missing -ne 0 ]; then echo "Install the missing tools, then run make lint again."; exit 1; fi

.PHONY: lint
lint: lint-tools lint-md lint-sh lint-editorconfig lint-docker lint-actions lint-yaml lint-helm-schema lint-openapi lint-go ## Run every linter except commit messages

.PHONY: lint-md
lint-md: ## Lint tracked Markdown files (markdownlint-cli2) and check their relative links
	git ls-files -z '*.md' | xargs -0 markdownlint-cli2
	python3 scripts/check-md-links.py

.PHONY: lint-sh
lint-sh: ## Lint tracked shell scripts (shellcheck)
	git ls-files -z '*.sh' | xargs -0 shellcheck -x

.PHONY: lint-editorconfig
lint-editorconfig: ## Check .editorconfig rules (editorconfig-checker)
	editorconfig-checker

.PHONY: lint-docker
lint-docker: ## Lint the Dockerfile (hadolint)
	hadolint Dockerfile

.PHONY: lint-actions
lint-actions: ## Lint GitHub Actions workflows (actionlint)
	actionlint

.PHONY: lint-yaml
lint-yaml: ## Lint compose, workflow, and Helm CI YAML (yamllint)
	yamllint docker-compose.yml docker-compose.integrations.yml .github \
		deploy/helm/cloudipam/ci hadolint.yaml

.PHONY: lint-openapi
lint-openapi: ## Lint the OpenAPI contract (spectral; fails on errors only)
	spectral lint -F error api/openapi.yaml

.PHONY: lint-go
lint-go: ## Lint Go code (golangci-lint)
	golangci-lint run ./...

.PHONY: lint-commits
lint-commits: lint-tools ## Check commit messages in COMMITLINT_FROM..COMMITLINT_TO (commitlint)
	commitlint --from $(COMMITLINT_FROM) --to $(COMMITLINT_TO)

.PHONY: vulncheck
vulncheck: ## Scan dependencies and code for known Go vulnerabilities (govulncheck)
	$(GO) run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...

.PHONY: lint-install
lint-install: ## Install the pinned linters (CI; Linux)
	$(GO) install github.com/rhysd/actionlint/cmd/actionlint@$(ACTIONLINT_VERSION)
	$(GO) install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)
	$(GO) install github.com/editorconfig-checker/editorconfig-checker/v4/cmd/editorconfig-checker@$(EDITORCONFIG_CHECKER_VERSION)
	curl -fsSL -o "$$($(GO) env GOPATH)/bin/hadolint" \
		https://github.com/hadolint/hadolint/releases/download/$(HADOLINT_VERSION)/hadolint-Linux-x86_64
	chmod +x "$$($(GO) env GOPATH)/bin/hadolint"
	npm install --global markdownlint-cli2@$(MARKDOWNLINT_CLI2_VERSION) \
		@stoplight/spectral-cli@$(SPECTRAL_VERSION) \
		@commitlint/cli@$(COMMITLINT_VERSION) \
		@commitlint/config-conventional@$(COMMITLINT_VERSION)
	sudo apt-get update
	sudo apt-get install -y yamllint

##@ Tests

# Coverage floors in percent; raise them as coverage grows. COVER_MIN counts the
# packages that have tests, run without a database. COVER_DB_MIN counts all of
# internal/ with the database tests on, so the repository layer is included.
COVER_MIN    ?= 28
COVER_DB_MIN ?= 55
COVER_CHECK   = awk -v min=$(1) '/^total:/ { sub("%","",$$NF); print "coverage " $$NF "% (min " min "%)"; if ($$NF+0 < min) exit 1 }'

.PHONY: test
test: ## Go unit tests, failing below COVER_MIN percent coverage
	@mkdir -p bin
	$(GO) test -coverprofile=bin/cover.out ./...
	@$(GO) tool cover -func=bin/cover.out | $(call COVER_CHECK,$(COVER_MIN))

.PHONY: test-godb
test-godb: db-up ## Go tests that need PostgreSQL (each test gets its own database), failing below COVER_DB_MIN
	@mkdir -p bin
	IPAM_TEST_DATABASE_URL='$(DB_URL)' $(GO) test -coverpkg=./internal/... -coverprofile=bin/cover-db.out ./...
	@$(GO) tool cover -func=bin/cover-db.out | $(call COVER_CHECK,$(COVER_DB_MIN))

.PHONY: test-sql
test-sql: db-up bin/ipamd ## SQL invariant tests, each on a freshly migrated database
	@set -euo pipefail; fail=0; \
	for f in test/sql/invariants.sql test/sql/iam_invariants.sql test/sql/audit_invariants.sql test/sql/capacity_invariants.sql test/sql/alert_silence_invariants.sql test/sql/super_admin_race.sh test/sql/secondary_overlap_race.sh; do \
		$(PSQL_DB) -d postgres -qc 'DROP DATABASE IF EXISTS $(SQL_TEST_DB) WITH (FORCE)' -c 'CREATE DATABASE $(SQL_TEST_DB)'; \
		IPAM_DATABASE_URL='postgres://ipam:$(IPAM_DB_PASSWORD)@127.0.0.1:$(IPAM_DB_PORT)/$(SQL_TEST_DB)?sslmode=disable' \
			IPAM_LOG_LEVEL=warn bin/ipamd migrate; \
		if [[ "$$f" = *.sh ]]; then \
			echo "== $$f"; \
			out=$$(PSQL="$(COMPOSE) exec -T db psql -U ipam -d $(SQL_TEST_DB)" "./$$f" 2>&1) || fail=1; \
		else \
			echo "== $$f"; \
			out=$$($(COMPOSE) exec -T db psql -U ipam -d $(SQL_TEST_DB) -qtA < $$f 2>&1 | grep -E '^(PASS|FAIL)' || true); \
		fi; \
		echo "$$out"; \
		if [ -z "$$out" ] || grep -q '^FAIL' <<<"$$out"; then fail=1; fi; \
	done; \
	$(PSQL_DB) -d postgres -qc 'DROP DATABASE IF EXISTS $(SQL_TEST_DB) WITH (FORCE)'; \
	exit $$fail

.PHONY: test-e2e
test-e2e: db-up bin/ipamd bin/fakeidp bin/ipamctl ## API, audit, import/export, log export, IAM, managed-deployment and demo-mode end-to-end tests, each on a fresh database
	./scripts/e2e.sh api audit transfer logexport webhook ratelimit cli iam managed demo

.PHONY: test-load
test-load: db-up bin/ipamd ## Time the main calls on 1,000 blocks, 10,000 stages and 50,000 subnetworks (about two minutes)
	./scripts/e2e.sh load

.PHONY: test-integrations
test-integrations: db-up bin/ipamd ## Elastic, Splunk and Alertmanager end-to-end against the real services in Docker (slow: Splunk starts in minutes)
	@trap '$(COMPOSE_IT) rm -sfv $(IT_SERVICES)' EXIT; $(COMPOSE_IT) up -d $(IT_SERVICES) && ./scripts/e2e.sh integrations

.PHONY: test-backup
test-backup: db-up bin/ipamd ## Backup round trip: pg_dump to an S3 container, restore, compare
	./scripts/backup-restore-test.sh

.PHONY: helm-lint
# CRD kinds are skipped here; `make test-helm` applies them to a real API server.
helm-lint: ## Lint the Helm chart and validate its manifests with kubeconform
	helm lint $(CHART)
	@for bad in logLevel=bogus seed.enabled=true settings.utilizationWarningThreshold=2 'iam.identityProviders[0]=x' gateway.create.enabled=true gateway.create.protocol=TCP; do \
		helm template ipam $(CHART) --set "$$bad" >/dev/null 2>&1 && { echo "values.schema.json accepted --set $$bad"; exit 1; }; done; true
	helm template ipam $(CHART) | $(GO) run $(KUBECONFORM) -strict -summary -skip ServiceMonitor,PrometheusRule,Gateway,HTTPRoute,ExternalSecret -
	helm template ipam $(CHART) -f $(CHART)/ci/kind-values.yaml --set worker.enabled=false,gateway.enabled=true,backup.target.type=gcs \
		| $(GO) run $(KUBECONFORM) -strict -summary -skip ServiceMonitor,PrometheusRule,Gateway,HTTPRoute,ExternalSecret -
	helm template ipam $(CHART) -f $(CHART)/ci/options-values.yaml \
		| $(GO) run $(KUBECONFORM) -strict -summary -skip ServiceMonitor,PrometheusRule,Gateway,HTTPRoute,ExternalSecret -

# The $ref fragments under schema/ carry what annotations cannot say (if/then, exclusive bounds).
HELM_SCHEMA_RUN = $(GO) run $(HELM_SCHEMA) --values $(CHART)/values.yaml --bundle --bundle-without-id --bundle-root $(CHART) --indent 2

.PHONY: helm-schema
helm-schema: ## Regenerate values.schema.json from the # @schema annotations in values.yaml
	$(HELM_SCHEMA_RUN) --output $(CHART)/values.schema.json

.PHONY: lint-helm-schema
lint-helm-schema: ## Check values.schema.json is what `make helm-schema` generates
	@$(HELM_SCHEMA_RUN) --output $(CHART)/values.schema.check >/dev/null 2>&1 \
		&& diff -q $(CHART)/values.schema.json $(CHART)/values.schema.check >/dev/null \
		|| { echo "values.schema.json is out of date: run make helm-schema and commit it"; exit 1; }

.PHONY: test-helm
test-helm: ## Install the Helm chart into a kind cluster (KIND_CLUSTER) and test it end to end
	CONTAINER=$(CONTAINER) ./scripts/helm-kind-test.sh

.PHONY: test-ui
test-ui: db-up bin/ipamd ## UI smoke test with Playwright (screenshots in ./shots)
	./scripts/e2e.sh ui

.PHONY: demo
demo: db-up bin/ipamd ## Build the browser demo in demo/dist and check it against a real server
	./scripts/demo.sh

.PHONY: demo-video
demo-video: db-up bin/ipamd ## Record the web UI tour in the README (docs/images/demo-*.gif)
	./scripts/demo.sh video

.PHONY: test-all
test-all: check test-godb test-sql test-e2e ## Everything except the UI test
