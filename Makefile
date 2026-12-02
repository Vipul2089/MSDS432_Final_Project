SHELL := /bin/bash
.DEFAULT_GOAL := help

MERMAID_CLI  := npx --yes @mermaid-js/mermaid-cli@11
MARKDOWNLINT := npx --yes markdownlint-cli2@0.18.1
DIAGRAM_DIR  := docs/diagrams
DIAGRAMS_SRC := $(wildcard $(DIAGRAM_DIR)/*.mmd)
DIAGRAMS_PNG := $(DIAGRAMS_SRC:.mmd=.png)

.PHONY: help
help: ## Show available targets
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z0-9_-]+:.*## / {printf "  \033[36m%-30s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

COMPOSE := docker compose --env-file .env -f deploy/compose/compose.yaml

.env:
	cp .env.example .env

.PHONY: up
up: .env ## Build and start the local stack
	$(COMPOSE) up -d --build

.PHONY: down
down: ## Stop the stack (data volumes are kept)
	$(COMPOSE) down

.PHONY: clean
clean: ## Stop the stack and delete its data volumes
	$(COMPOSE) down -v

.PHONY: ps
ps: ## Show container status
	$(COMPOSE) ps

.PHONY: logs
logs: ## Follow service logs (make logs s=router)
	$(COMPOSE) logs -f $(s)

.PHONY: load
load: ## Generate log files into the ingest inbox (make load args="-target-gb 0.1")
	$(COMPOSE) run --rm loadgen $(args)

.PHONY: demo
demo: ## Lifecycle demo on an empty stack: make clean up demo
	scripts/demo.sh

.PHONY: test-failure-dlm-crash
test-failure-dlm-crash: ## Failure test: kill dlm while it copies a partition to COLD
	python3 test/failure/run.py dlm-crash

.PHONY: test-failure-lost-cold-file
test-failure-lost-cold-file: ## Failure test: lose a COLD file before verification
	python3 test/failure/run.py lost-cold-file

# Google Cloud settings come from the git-ignored .env files, so anyone can
# deploy to their own project (docs/guides/gke-deployment.md).
env_value    = $(shell sed -n 's/^$(1)=//p' $(2) 2>/dev/null | tail -1)
GCP_PROJECT ?= $(call env_value,GCP_PROJECT,.env)
GCP_REGION  ?= $(or $(call env_value,GCP_REGION,.env),us-central1)
GCS_BUCKET  ?= $(call env_value,OBJECT_STORE_BUCKET,deploy/k8s/base/.env)
IMAGE        = $(GCP_REGION)-docker.pkg.dev/$(GCP_PROJECT)/obsfabric/obsfabric
# The image tag is the commit, marked -dirty if the build inputs have uncommitted changes.
IMAGE_TAG    = $(shell git rev-parse --short HEAD)$(shell git diff --quiet HEAD -- Dockerfile go.mod go.sum cmd internal || echo -dirty)
require_gcp  = @test -n "$(GCP_PROJECT)" || { echo "Set GCP_PROJECT in .env" >&2; exit 1; }

.PHONY: cloud-image-build
cloud-image-build: ## Build the service image in Cloud Build and push it to Artifact Registry
	$(require_gcp)
	gcloud builds submit --project $(GCP_PROJECT) --region $(GCP_REGION) --config cloudbuild.yaml \
	  --substitutions _REGION=$(GCP_REGION),_TAG=$(IMAGE_TAG)

.PHONY: gke-deploy
gke-deploy: ## Deploy the stack to the current kubectl context (a GKE cluster), using the cloud image
	$(require_gcp)
	@echo "Deploying to $$(kubectl config current-context)"
	kubectl kustomize --load-restrictor LoadRestrictionsNone deploy/k8s/base \
	  | sed 's|image: obsfabric:dev|image: $(IMAGE):latest|' | kubectl apply --server-side -f -

.PHONY: cloud-purge
cloud-purge: ## DELETES all paid cloud resources: GKE clusters, disks, bucket data, images (asks first; keeps the project)
	$(require_gcp)
	@test -n "$(GCS_BUCKET)" || { echo "Set OBJECT_STORE_BUCKET in deploy/k8s/base/.env" >&2; exit 1; }
	GCP_PROJECT=$(GCP_PROJECT) GCP_REGION=$(GCP_REGION) GCS_BUCKET=$(GCS_BUCKET) scripts/cloud-purge.sh

.PHONY: test
test: ## Run Go vet and unit tests
	go vet ./...
	go test ./...

.PHONY: docs-diagrams
docs-diagrams: $(DIAGRAMS_PNG) ## Render Mermaid diagrams to PNG

$(DIAGRAM_DIR)/%.png: $(DIAGRAM_DIR)/%.mmd
	$(MERMAID_CLI) --quiet --input "$<" --output "$@" --scale 2 --backgroundColor white

.PHONY: docs-lint
docs-lint: ## Lint all Markdown files
	$(MARKDOWNLINT) "**/*.md" "#node_modules"

.PHONY: docs
docs: docs-diagrams docs-lint ## Render diagrams and lint documentation

EDA_VENV      := eda/.venv
EDA_PYTHON    := $(EDA_VENV)/bin/python
EDA_NOTEBOOKS := eda/01_nslkdd_eda.ipynb eda/02_cloudtrail_eda.ipynb

.PHONY: eda-setup
eda-setup: ## Create the EDA virtual environment
	python3 -m venv $(EDA_VENV)
	$(EDA_PYTHON) -m pip install --quiet --requirement eda/requirements.txt

.PHONY: eda-data
eda-data: ## Download the raw datasets into data/raw
	eda/download_data.sh

.PHONY: eda
eda: ## Run the EDA notebooks top to bottom and save their outputs
	$(EDA_PYTHON) -m jupyter nbconvert --to notebook --execute --inplace \
		--ExecutePreprocessor.timeout=900 $(EDA_NOTEBOOKS)
	@echo "Updated notebooks, docs/eda/figures, and docs/eda/results"
