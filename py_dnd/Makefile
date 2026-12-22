include ../makefiles/common.mk
include ../makefiles/container.mk
include ../makefiles/postgres.mk
include ../makefiles/keycloak.mk


CONTAINER_RUNNER=docker # e.g. podman or docker

ENV_FILE = .env

CONTAINER_IMAGE = ttrpg-api/py_dnd
CONTAINER_IMAGE_NAME = ttrpg-api-dnd
define CONTAINER_RUN_ARGS
--env-file $(ENV_FILE) -dit -p 8001:8001
endef

################################################################################
# App
################################################################################
.PHONY: alembic-upgrade db-up run compose-up compose-down mkdocs-run

alembic-upgrade:
	# passing in override variable `db_override` to be read in `migrations/env.py`
	poetry run alembic upgrade head

db-up:
	make postgres-up
	sleep 2
	make alembic-upgrade
	make load-seed-data

run:
	# poetry env use python3 && poetry run uvicorn py_dnd.main:app
	poetry run uvicorn --host=127.0.0.1 --port=8001 py_dnd.main:app --reload --reload-dir=py_dnd

compose-up:
	${CONTAINER_RUNNER} compose \
		-f deploy/docker-compose.yml \
		-f ../deploy/postgres/postgres.compose.yml \
		-f ../deploy/keycloak/keycloak.compose.yml \
		-p ${CONTAINER_PROJECT_NAME} \
		up -d

compose-down:
	${CONTAINER_RUNNER} compose \
		-f deploy/docker-compose.yml \
		-f ../deploy/postgres/postgres.compose.yml \
		-p ${CONTAINER_PROJECT_NAME} \
		down

mkdocs-run:
	poetry run mkdocs serve --dev-addr=127.0.0.1:8102
################################################################################
# Code generation
################################################################################
.PHONY: vtt-models vtt-models-check

# The ETL repo writes the VTT spell schema; py_dnd and go_dnd read the copy in ttrpg-api/schemas/.
# Generator options live in pyproject.toml [tool.datamodel-codegen.profiles.vtt_spell].
VTT_SCHEMA_SRC ?= ../../ttrpg-data-dnd/playwright-data/schemas/vtt_spell.v1.schema.json
VTT_SCHEMA = ../schemas/vtt_spell.v1.schema.json

vtt-models: ## Copy the ETL's VTT spell schema and regenerate the Pydantic models
	@test -f $(VTT_SCHEMA_SRC) || { echo "$(VTT_SCHEMA_SRC) not found: run make vtt_schema in the ETL repo"; exit 1; }
	@mkdir -p $(dir $(VTT_SCHEMA))
	@cp $(VTT_SCHEMA_SRC) $(VTT_SCHEMA)
	@echo "Copied $(VTT_SCHEMA_SRC) -> $(VTT_SCHEMA)"
	@poetry run datamodel-codegen --profile vtt_spell
	@echo "Generated the VTT models"

vtt-models-check: ## Fail if the schema copy or the generated VTT models are out of date
	@if [ -f $(VTT_SCHEMA_SRC) ]; then \
		cmp -s $(VTT_SCHEMA_SRC) $(VTT_SCHEMA) || { echo "$(VTT_SCHEMA) differs from the ETL's schema: run make vtt-models"; exit 1; }; \
	else \
		echo "ETL repo not found; checking the models against the copy only"; \
	fi
	@poetry run datamodel-codegen --profile vtt_spell --check || { echo "The VTT models are out of date: run make vtt-models"; exit 1; }
	@echo "VTT models are up to date"
################################################################################
# Testing
################################################################################
.PHONY: alembic-upgrade-testing test-unit test-unit-html test-integration test-integration-html

TEST_PATH=tests
COVERAGE_PATH=htmlcov/py_dnd
INTEGRATION_TEST_PATH=${TEST_PATH}/integration
INTEGRATION_COVERAGE_PATH=${COVERAGE_PATH}/integration
UNIT_TEST_PATH=${TEST_PATH}/unit
UNIT_COVERAGE_PATH=${COVERAGE_PATH}/unit
# SEED=<n> repeats a run's random picks (every run prints its seed); SKIP_D20=1 skips the d20
SEED ?=
SKIP_D20 ?=
PYTEST_FLAGS=--seed="${SEED}" --skip-d20="${SKIP_D20}" -v --cov=py_dnd ${PYTEST_EXTRA}
# the testing container's database, as the app and Alembic read it
TEST_DB_URI=postgresql+asyncpg://postgres:admin@localhost:${CONTAINER_POSTGRES_TEST_PORT}/${POSTGRES_DATABASE_NAME}

# Alembic reads its database from POSTGRES_MASTER_URI (migrations/env.py)
alembic-upgrade-testing:
	POSTGRES_MASTER_URI="${TEST_DB_URI}" poetry run alembic upgrade head

test-unit:
	poetry run pytest ${UNIT_TEST_PATH} ${PYTEST_FLAGS}

test-unit-html:
	poetry run pytest ${UNIT_TEST_PATH} ${PYTEST_FLAGS} --cov-report=html:${UNIT_COVERAGE_PATH} && open ${UNIT_COVERAGE_PATH}/index.html

# For integration: the testing container (port 5433), migrated, then the tests (tests/integration/conftest.py points
# the app at it), then the container goes whether they passed or not; make fails when they did
test-integration:
	make postgres-up-testing
	until ${CONTAINER_RUNNER} exec ${POSTGRES_CONTAINER_NAME_TESTING} pg_isready -h 127.0.0.1 -U postgres -q; do sleep 1; done
	make alembic-upgrade-testing
	status=0; POSTGRES_TEST_URI="${TEST_DB_URI}" poetry run pytest ${INTEGRATION_TEST_PATH} ${PYTEST_FLAGS} --maxfail=1 \
		|| status=$$?; make postgres-down-testing; exit $$status

test-integration-html:
	make test-integration PYTEST_EXTRA="--cov-report=html:${INTEGRATION_COVERAGE_PATH}" && open ${INTEGRATION_COVERAGE_PATH}/index.html

################################################################################
# Utility
################################################################################
.PHONY: load-seed-data podman-init obliterate-migration k8s-deploy-keycloak

# Load in seed data -> source, dnd_class, spell, spell-to-class
load-seed-data:
	poetry run python3 scripts/load_seeds.py

.PHONY: migration alembic-check schema-check
# After a revision: mirror it in go_dnd/migrations, then this diffs the two (go_dnd/migrations/README.md)
schema-check:
	../scripts/dnd_schema.sh check

# Proper versioning from revision 42fc01dee024 on: every model change gets a revision.
# make migration name="add character tables"
migration:
	poetry run alembic revision --autogenerate -m "$(name)"
# Fails when the models and the database differ (a model change with no revision, or one not applied)
alembic-check:
	poetry run alembic check

# Wipes every dnd table and re-inits. Only while nothing but reloadable catalog data exists
# (DECISIONS.md, "Fresh Alembic init until characters"); don't use once characters are stored.

# TODO: remove
# temporary
podman-init:
	rm -rf ~/.local/share/containers/podman && rm -rf ~/.config/containers && podman machine init

obliterate-migration:
	echo "My grandfather's deck has no pathetic cards, Kaiba!"
	poetry run alembic downgrade -1 && rm -rf ~/projects/ttrpg/ttrpg-api/py_dnd/migrations/versions/* && poetry run alembic revision --autogenerate -m "init" && poetry run alembic upgrade head

container-build-all:
	${CONTAINER_RUNNER} build --network=host -f deploy/Dockerfile -t py_dnd -t latest --target development .
	${CONTAINER_RUNNER} build --network=host -f ../deploy/keycloak/Dockerfile -t keycloak -t latest .
	# no docker file for postgresql

k3d-create:
	k3d cluster create ttrpg

k3d-delete:
	k3d cluster delete ttrpg

k3d-load-image-all:
	k3d image import py_dnd:latest -c ttrpg
	k3d image import keycloak:latest -c ttrpg
	# no docker file for postgresql

k3s-load-image-all:
	docker save py_dnd:latest | sudo k3s ctr images import -
	docker save keycloak:latest | sudo k3s ctr images import -
	# no docker file for postgresql

k8s-deploy-all-old:
	# PostgreSQL
	# kubectl apply -f ../deploy/postgres/master-pvc.deployment.yml
	kubectl apply -f ../deploy/postgres/keycloak.init.deployment.yml
	kubectl apply -f ../deploy/postgres/master.deployment.yml
	# kubectl apply -f ../deploy/postgres/replica-pvc.deployment.yml
	kubectl apply -f ../deploy/postgres/replica.deployment.yml
	# keycloak
	openssl req -subj '/CN=test.keycloak.org/O=Test Keycloak./C=US' -newkey rsa:2048 -nodes -keyout key.pem -x509 -days 365 -out certificate.pem
	kubectl create secret tls example-tls-secret --cert certificate.pem --key key.pem
	kubectl create secret generic keycloak-db-secret \
		--from-literal=username=admin \
		--from-literal=password=admin
	kubectl apply -f ../deploy/keycloak/deployment.yml
	# FastAPI
	kubectl apply -f ./deploy/deployment.yml

k8s-deploy-keycloak-initial:
	# create TLS cert
	openssl req -x509 -sha256 -nodes -days 365 -newkey rsa:2048 -keyout auth-tls.key -out auth-tls.crt -subj "/CN=auth.localtest.me/O=hotel"
	# kubectl delete secret tls auth-tls-secret
	kubectl create secret tls auth-tls-secret --key auth-tls.key --cert auth-tls.crt
	# deploy Keycloak cluster
	# kubectl apply -f ../deploy/keycloak/kc.service.yml
	# kubectl apply -f ../deploy/keycloak/kc.deployment.yml
	# # create HTTPS ingress for Keycloak
	# kubectl apply -f ../deploy/keycloak/kc.ingress.yml

k8s-deploy-keycloak:
	# deploy Keycloak cluster
	kubectl apply -f ../deploy/keycloak/kc.service.yml
	kubectl apply -f ../deploy/keycloak/kc.deployment.yml
	# create HTTPS ingress for Keycloak
	kubectl apply -f ../deploy/keycloak/kc.ingress.yml

k8s-deploy-all:
	# PostgreSQLd
	kubectl apply -f ../deploy/postgres/keycloak.init.deployment.yml
	kubectl apply -f ../deploy/postgres/master.service.yml
	kubectl apply -f ../deploy/postgres/master.deployment.yml
	kubectl apply -f ../deploy/postgres/replica.service.yml
	kubectl apply -f ../deploy/postgres/replica.deployment.yml
	# keycloak
	make k8s-deploy-keycloak
	# FastAPI
	kubectl apply -f ./deploy/service.yml
	kubectl apply -f ./deploy/deployment.yml

k8s-purge-all:
	kubectl delete all --all --all-namespaces
	kubectl delete secrets --all --all-namespaces
	kubectl delete configmap --all --all-namespaces
	kubectl delete pvc --all --all-namespaces
	kubectl delete pv --all
	# kubectl delete crd --all
	# kubectl delete serviceaccount --all --all-namespaces
	# kubectl delete networkpolicy --all --all-namespaces

k3s-restart:
	sudo systemctl restart k3s
