.PHONY: build demo test

build:
	cd web && npm ci && npm run build
	go build -o softrouter .

demo: build
	./softrouter -demo

test:
	cd web && npm ci && npm run build
	go test ./...
