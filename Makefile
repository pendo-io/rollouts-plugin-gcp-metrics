SHELL := /bin/bash

BIN := rollouts-plugin-gcp-metrics

.PHONY: build
build:
	CGO_ENABLED=0 go build -ldflags="-s -w" -o $(BIN) main.go

.PHONY: build-debug
build-debug:
	CGO_ENABLED=0 go build -gcflags="all=-N -l" -o $(BIN) main.go

.PHONY: release
release:
	CGO_ENABLED=0 GOOS=linux  GOARCH=amd64 go build -ldflags="-s -w" -o $(BIN)-linux-amd64  main.go
	CGO_ENABLED=0 GOOS=linux  GOARCH=arm64 go build -ldflags="-s -w" -o $(BIN)-linux-arm64  main.go
	CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -ldflags="-s -w" -o $(BIN)-darwin-amd64 main.go
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -ldflags="-s -w" -o $(BIN)-darwin-arm64 main.go

.PHONY: test
test:
	go test ./...

.PHONY: lint
lint:
	go vet ./...

.PHONY: tidy
tidy:
	go mod tidy

.PHONY: clean
clean:
	rm -f $(BIN) $(BIN)-linux-amd64 $(BIN)-linux-arm64 $(BIN)-darwin-amd64 $(BIN)-darwin-arm64

# Usage: make tag-release TAG=v1.2.3 [REMOTE=origin] [SIGN=false]
REMOTE ?= origin
SIGN ?= true
.PHONY: tag-release
tag-release:
	@if [[ ! "$(TAG)" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[a-zA-Z0-9.]+)?$$ ]]; then \
		echo "Bad tag format: '$(TAG)' (expected vX.Y.Z or vX.Y.Z-suffix)"; exit 1; \
	fi
	@echo "Tagging $(TAG)$(if $(filter true,$(SIGN)), (signed), (unsigned))"
	git tag $(if $(filter true,$(SIGN)),-s) -a $(TAG) -m "Releasing $(TAG)"
	@read -p "Push $(TAG) to $(REMOTE)? [y/N] " confirm && \
		if [ "$$confirm" = "y" ] || [ "$$confirm" = "Y" ]; then \
			git push $(REMOTE) $(TAG); \
		else \
			echo "Skipped push. Run: git push $(REMOTE) $(TAG)"; \
		fi
