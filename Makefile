TOOLS := github.com/a-h/templ/cmd/templ@v0.3.1118

.PHONY: tools generate build test lint tidy run validate

tools:
	go install $(TOOLS)

generate:
	templ generate

build: generate
	go build -o bin/bulagent ./cmd/bulagent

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