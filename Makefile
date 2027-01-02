TOOLS := github.com/a-h/templ/cmd/templ@v0.3.1118

.PHONY: tools generate build image test lint tidy run validate

tools:
	go install $(TOOLS)

generate:
	templ generate

IMAGE ?= bulagent-agent:latest

build: generate image
	go build -o bin/bulagent ./cmd/bulagent

image:
	@if command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1; then \
		docker build -t $(IMAGE) -f deploy/Dockerfile.agent . ; \
	else \
		echo "docker unavailable — skipping agent image build" ; \
	fi

test: generate
	go test ./...

lint:
	golangci-lint run

tidy:
	go get -u ./... && go mod tidy

run: generate
	go run ./cmd/bulagent

validate:
	./deploy/validate.sh