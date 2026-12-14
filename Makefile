.PHONY: check fmt-check mod-check vet test test-memory

check: fmt-check mod-check vet test test-memory

fmt-check:
	@unformatted=$$(gofmt -l .) || exit $$?; \
	if [ -n "$$unformatted" ]; then \
		printf 'Run gofmt on:\n%s\n' "$$unformatted"; \
		exit 1; \
	fi

mod-check:
	go mod tidy -diff
	go mod verify

vet:
	go vet ./...

test:
	go test -race -count=1 ./...

# The parsertest memory check scans 64 MiB per parser. The race detector
# makes it too slow, so it runs here without -race.
test-memory:
	go test -count=1 -run 'Conformance/memory$$' ./...
