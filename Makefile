BIN     := $(HOME)/.local/bin
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
FLAGS   := -trimpath -ldflags "-s -w -X main.version=$(VERSION)"

build:
	go build $(FLAGS) -o homedev .

test:
	go vet ./...
	go test ./...

# Links `dev` only if the name is free or already ours.
install: build
	@mkdir -p $(BIN); install -m 755 homedev $(BIN)/homedev
	@found=$$(command -v dev || true); \
	if [ -z "$$found" ] || [ "$$(readlink "$$found")" = "$(BIN)/homedev" ] || [ "$$(readlink "$$found")" = "$(CURDIR)/homedev" ]; then \
		ln -sfn $(BIN)/homedev $(BIN)/dev; echo "installed: homedev and dev in $(BIN)"; \
	else \
		echo "installed: $(BIN)/homedev"; echo "'dev' already exists ($$found), so it was left alone"; \
	fi

dist:
	for os in darwin linux; do for arch in amd64 arm64; do \
		out=dist/build/$${os}_$$arch; mkdir -p $$out && \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build $(FLAGS) -o $$out/homedev . && \
		cp LICENSE README.md $$out/ && \
		tar -czf dist/homedev_$${os}_$$arch.tar.gz -C $$out . || exit 1; \
	done; done
	cd dist && shasum -a 256 *.tar.gz > checksums.txt

.PHONY: build test install dist
