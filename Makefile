BINARY := bin/holtwinters
PKG := ./cmd/holtwinters
LDFLAGS := -s -w

.PHONY: build test vet clean

build:
	CGO_ENABLED=0 go build -ldflags="$(LDFLAGS)" -o $(BINARY) $(PKG)

test:
	go test -race ./...

vet:
	go vet ./...

clean:
	rm -rf bin/
