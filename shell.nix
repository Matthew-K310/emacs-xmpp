{
  pkgs ? import <nixpkgs> { },
}:

pkgs.mkShell {
  buildInputs = with pkgs; [
    go
    gopls
    gotools
    go-tools
    delve
    air

    gomodifytags

    wireshark
    tcpdump

    jq
    just
  ];

  shellHook = ''
    echo "XMPP Development Environment"
    echo "Go version: $(go version | cut -d' ' -f3)"
    echo ""
    echo "Available commands:"
    echo "  go run .              - Run the application"
    echo "  go build              - Build binary"
    echo "  go test ./...         - Run tests"
    echo "  dlv debug             - Debug with Delve"
    echo ""
  '';
}
