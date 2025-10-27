run:
    go run ./cmd/daemon/main.go

build:
    go build -o bin/xmpp-daemon ./cmd/daemon

test:
    go test ./...

clean:
    rm -rf bin/
