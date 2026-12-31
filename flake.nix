{
  description = "bulagent — pinned dev environment";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
  };

  outputs = { self, nixpkgs }:
    let
      systems = [ "x86_64-linux" "aarch64-linux" "aarch64-darwin" ];
      forAll = f: nixpkgs.lib.genAttrs systems (s: f nixpkgs.legacyPackages.${s});
    in {
      devShells = forAll (pkgs: {
        default = pkgs.mkShell {
          name = "bulagent";
          packages = with pkgs; [
            go # newest stable in nixpkgs (>= 1.22 required)
            golangci-lint
            gopls
            git
            curl
          ];
          shellHook = ''
            export PATH="$(go env GOPATH)/bin:$PATH"
            echo "bulagent dev shell — $(go version)"
          '';
        };
      });
    };
}