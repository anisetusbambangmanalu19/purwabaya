GOWORK ?= off
BIN     := purwabaya
PKG     := equnix.asia/purwabaya/cmd/purwabaya

.PHONY: build test vet smoke clean install install-service docs

build:
	CGO_ENABLED=0 GOWORK=$(GOWORK) go build -o $(BIN) $(PKG)

test:
	GOWORK=$(GOWORK) go test ./...

# Manager integration tests drive real nftables and need CAP_NET_ADMIN.
test-root:
	sudo GOWORK=$(GOWORK) "$$(which go)" test ./... -v

vet:
	GOWORK=$(GOWORK) go vet ./...

# Full acceptance test (brief §11 step 14): CLI flow + two-node HTTP
# replication over network namespaces. Needs root.
smoke: build
	sudo GOWORK=$(GOWORK) env PATH="$$PATH" bash scripts/smoke_test.sh

install: build
	install -m 0755 $(BIN) /usr/local/bin/$(BIN)

# Installs the systemd unit and reloads the daemon. Does not enable/start it
# -- run `systemctl enable --now purwabaya` yourself once configured.
install-service: install
	install -m 0644 deploy/systemd/purwabaya.service /etc/systemd/system/purwabaya.service
	systemctl daemon-reload

docs:
	bash scripts/gen_docs.sh

clean:
	rm -f $(BIN) .smoke-purwabaya
