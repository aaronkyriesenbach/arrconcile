VERSION ?= dev
IMAGE ?= holyarrs-declarative:$(VERSION)

.PHONY: build test vet fmt image integration up down schema clean k8s-test k8s-down

build:
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$(VERSION)" -o bin/holyarrs-declarative ./cmd/holyarrs-declarative

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -l -w cmd internal

image:
	docker build --build-arg VERSION=$(VERSION) -t $(IMAGE) .

up:
	./test/up.sh

down:
	./test/down.sh

integration: build up
	HADECL_INTEGRATION=1 go test -count=1 -timeout 20m ./test/integration/...

schema: build
	./bin/holyarrs-declarative schema -live -config test/integration.yaml > bin/config.schema.json

k8s-test: image
	DECLARATIVE_IMAGE=$(IMAGE) ./test/k8s.sh

k8s-down:
	kind delete cluster --name hadecl

clean:
	rm -rf bin dist
