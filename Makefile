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

# How to start each Worker from its folder, as `make ide` prints it. An IDE runs
# the same entry point: see "Run a Worker from your IDE" in the README.
IDE_RUN_python     = uv run --package banking-demo-workflows worker   (banking_workflows/worker.py, from the repository root)
IDE_RUN_go         = cd workflows/go && go run .   (main.go)
IDE_RUN_typescript = cd workflows/typescript && npm install && npm run build && npm start   (src/worker.ts)
IDE_RUN_java       = cd workflows/java && gradle run   (main class banking.BankingWorker)
IDE_RUN_dotnet     = cd workflows/dotnet && dotnet run   (Program.cs)
IDE_RUN_ruby       = cd workflows/ruby && bundle install && bundle exec ruby worker.rb
IDE_RUN_php        = cd workflows/php && composer install && php serve.php   (needs rr on PATH)
IDE_RUN_rust       = cd workflows/rust && cargo run --release   (src/main.rs)

ide: ## Start everything but the Worker, and publish the callback port, to run the Worker from your IDE
	docker compose --profile "*" rm --stop --force $(addprefix worker-,$(WORKERS))
	$(COMPOSE) --file docker-compose.yml --file docker-compose.ide.yml up --build --detach --wait \
		$(if $(CLOUD_ENV),,temporal) backend $(if $(ENCRYPT),codec-server)
	@echo ""
	@echo "  App:       http://localhost:8000"
	@echo "  Temporal:  $(if $(CLOUD_ENV),the Namespace in $(CLOUD_ENV),localhost:7233; UI at http://localhost:8233)"
	@echo ""
	@echo "  Now start the $(WORKER) Worker from your IDE, with this environment variable:"
	@echo "    BANKING_BACKEND_URL=http://127.0.0.1:8001"
	$(if $(ENCRYPT),@echo "    BANKING_ENCRYPT=1")
	$(if $(CLOUD_ENV),@echo "    and the TEMPORAL_ settings from $(CLOUD_ENV)")
	@echo "  From a terminal, at the repository root:"
	@echo "    export BANKING_BACKEND_URL=http://127.0.0.1:8001"
	@echo "    $(IDE_RUN_$(WORKER))"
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
