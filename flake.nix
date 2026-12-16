{
  description = "Spacelift homework: distributed object storage gateway";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
  };

  outputs = { self, nixpkgs }:
    let
      systems = [ "x86_64-linux" "aarch64-linux" "x86_64-darwin" "aarch64-darwin" ];
      forAllSystems = f: nixpkgs.lib.genAttrs systems (system: f (import nixpkgs { inherit system; }));
    in
    {
      devShells = forAllSystems (pkgs:
        let
          inherit (pkgs) lib;
        in
        {
          default = pkgs.mkShell {
            packages = [
              # Go toolchain (>= 1.24 as required by go.mod) and language server
              pkgs.go
              pkgs.gopls

              # Language server and developer tooling
              pkgs.gotools
              pkgs.delve
              pkgs.golangci-lint

              # Live reload for the gateway during development
              pkgs.air

              # Docker client + compose plugin for running/inspecting the stack
              pkgs.docker-client
              pkgs.docker-compose

              # Helpers for working with the gateway and RustFS nodes
              pkgs.bash
              pkgs.curl
              pkgs.jq
              pkgs.git
            ];

            shellHook = ''
              export GOPATH="$PWD/.go"
              export GOCACHE="$PWD/.go/cache"
              export PATH="$GOPATH/bin:$PATH"
              export CGO_ENABLED=1
            '';
          };
        });
    };
}
