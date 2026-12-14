include .env.docker
export $(shell sed 's/=.*//' .env.docker)

TEST_TAGS ?= unit,integration
TEST_VERBOSE ?= 

.PHONY: test-unit
test-unit:
	go test $(TEST_VERBOSE) ./... --cover -count=1 --tags=unit

.PHONY: test
test:
	docker compose down
	docker compose up --build -d db
	docker compose run --build migrate
	docker compose run --no-deps --build cqrs-test go test $(TEST_VERBOSE) ./... --cover -count=1 --tags=$(TEST_TAGS)
	docker compose down

-%:
	-@$(MAKE) $*
