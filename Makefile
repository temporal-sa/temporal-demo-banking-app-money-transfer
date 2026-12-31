# Every target runs in containers, so the host needs only Docker, Compose and make.
#
#   make demo                        local Temporal dev server
#   make demo ENCRYPT=1              add payload encryption and a codec server on :8081
#   make demo CLOUD_ENV=cloud.env    run against Temporal Cloud instead (see cloud.env.example)
#   make demo WORKER=go              run the Worker in another SDK: python (the default), go,
#                                    typescript, java, dotnet, ruby, php or rust
#   make ide WORKER=java             everything but the Worker; run the Worker from your IDE
#
# Pass the same ENCRYPT, CLOUD_ENV and WORKER to dev, worker and logs.

ENCRYPT ?=
CLOUD_ENV ?=
WORKER ?= python

WORKERS = python go typescript java dotnet ruby php rust

ifeq ($(filter $(WORKER),$(WORKERS)),)
$(error WORKER=$(WORKER) isn't one of python, go, typescript, java, dotnet, ruby, php, rust)
endif

ifneq ($(CLOUD_ENV),)
ifeq ($(wildcard $(CLOUD_ENV)),)
$(error CLOUD_ENV=$(CLOUD_ENV) doesn't exist; copy cloud.env.example and fill it in)
endif
endif

COMPOSE = BANKING_ENCRYPT=$(ENCRYPT) docker compose \
	$(if $(CLOUD_ENV),--env-file $(CLOUD_ENV),--profile local) \
	$(if $(ENCRYPT),--profile encrypt) \
	--profile $(WORKER)

# Only one Worker may poll the queue, so starting one stops the others, and the
# codec server too when ENCRYPT is off.
STOP_OTHERS = docker compose --profile "*" rm --stop --force \
	$(addprefix worker-,$(filter-out $(WORKER),$(WORKERS))) $(if $(ENCRYPT),,codec-server)

.DEFAULT_GOAL := help
.PHONY: help demo ide dev worker reset test logs down

help: ## List the targets
	@awk 'BEGIN {FS = ":.*## "} /^[a-z]+:.*## / {printf "  make %-7s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

demo: ## Build the images and start the whole stack in the background
	$(STOP_OTHERS)
	$(COMPOSE) up --build --detach --wait
	@echo ""
	@echo "  Worker:    $(WORKER)"
	@echo "  App:       http://localhost:8000"
	@echo "  Temporal:  $(if $(CLOUD_ENV),the Namespace in $(CLOUD_ENV),http://localhost:8233)"
	$(if $(ENCRYPT),@echo "  Codec:     http://localhost:8081 (set it as the codec endpoint in the Temporal UI)")
	@echo ""
	@echo "  Stop it with: make down"

# The file each IDE starts the Worker from, as `make ide` prints it. Step 3 of
# "Run the Worker in your IDE" in the README has the full steps.
IDE_ENTRY_python     = workflows/python/src/banking_workflows/worker.py (module banking_workflows.worker)
IDE_ENTRY_go         = workflows/go/main.go
IDE_ENTRY_typescript = workflows/typescript/package.json, the start script, after npm run build
IDE_ENTRY_java       = workflows/java/src/main/java/banking/BankingWorker.java
IDE_ENTRY_dotnet     = workflows/dotnet/Program.cs
IDE_ENTRY_ruby       = workflows/ruby/worker.rb
IDE_ENTRY_php        = php serve.php in workflows/php, with your IDE listening for Xdebug
IDE_ENTRY_rust       = workflows/rust/src/main.rs

ide: ## Start everything but the Worker, and publish the callback port, to run the Worker from your IDE
	docker compose --profile "*" rm --stop --force $(addprefix worker-,$(WORKERS))
	$(COMPOSE) --file docker-compose.yml --file docker-compose.ide.yml up --build --detach --wait \
		$(if $(CLOUD_ENV),,temporal) backend $(if $(ENCRYPT),codec-server)
	@printf '%s\n' "BANKING_BACKEND_URL=http://127.0.0.1:8001" "TEMPORAL_DEBUG=true" $(if $(ENCRYPT),"BANKING_ENCRYPT=1") > ide.env
	$(if $(CLOUD_ENV),@grep -E '^TEMPORAL_(ADDRESS|NAMESPACE|API_KEY)=.' $(CLOUD_ENV) >> ide.env || true)
	$(if $(CLOUD_ENV),@sed -n -e 's/^TEMPORAL_CERT_PATH=\(..*\)/TEMPORAL_TLS_CLIENT_CERT_PATH=\1/p' -e 's/^TEMPORAL_KEY_PATH=\(..*\)/TEMPORAL_TLS_CLIENT_KEY_PATH=\1/p' $(CLOUD_ENV) >> ide.env)
	@echo ""
	@echo "  App:       http://localhost:8000"
	@echo "  Temporal:  $(if $(CLOUD_ENV),the Namespace in $(CLOUD_ENV),localhost:7233; UI at http://localhost:8233)"
	@echo ""
	@echo "  Now start the $(WORKER) Worker with Debug in your IDE, from:"
	@echo "    $(IDE_ENTRY_$(WORKER))"
	@echo "  The Worker's environment variables are in ide.env."
	@echo "  In a JetBrains IDE, paste this line into Environment variables:"
	@paste -s -d ';' ide.env | sed 's/^/    /'
	@echo "  Steps: README, Run the Worker in your IDE, step 3."
	@echo ""
	@echo "  Stop it with: make down"

dev: ## Start the stack plus a Vite dev server on :5173; the server and the app reload on save
	$(STOP_OTHERS)
	$(COMPOSE) --file docker-compose.yml --file docker-compose.dev.yml up --build --watch

worker: ## Rebuild and restart the Worker alone, as after fixing the Bug in Workflow code by hand
	$(COMPOSE) up --build --detach --wait worker-$(WORKER)

reset: ## Terminate running transfers and clear the server's memory (local dev server only)
	@if [ -n "$(CLOUD_ENV)" ]; then echo "make reset only works on the local dev server"; exit 1; fi
	docker compose --profile local exec temporal temporal --disable-config-file workflow terminate \
		--query 'ExecutionStatus="Running"' --reason "make reset" --yes
	docker compose restart backend

test: ## Vet and race-test the server; test the Go, Java, TypeScript, Python, .NET, Ruby, PHP and Rust Workers; type-check, lint and build the frontend
	docker build --target test --file docker/server.Dockerfile .
	docker build --target frontend-test --file docker/server.Dockerfile .
	docker build --target test --file docker/worker-go.Dockerfile .
	docker build --target test --file docker/worker-java.Dockerfile .
	docker build --target test --file docker/worker-typescript.Dockerfile .
	docker build --target test --file docker/worker-python.Dockerfile .
	docker build --target test --file docker/worker-dotnet.Dockerfile .
	docker build --target test --file docker/worker-ruby.Dockerfile .
	docker build --target test --file docker/worker-php.Dockerfile .
	docker build --target test --file docker/worker-rust.Dockerfile .

logs: ## Follow the logs of every running service
	$(COMPOSE) logs --follow

down: ## Stop and remove every container, whichever options started it
	docker compose --profile "*" down --remove-orphans
