{
  description = "The server that owns an Elegoo Centauri Carbon: HTTP API, MCP and command line";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs =
    { self, nixpkgs }:
    let
      systems = [
        "x86_64-linux"
        "aarch64-linux"
      ];
      forAll = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});
    in
    {
      packages = forAll (pkgs: {
        default = pkgs.callPackage ./package.nix { };
      });

      nixosModules.default = import ./module.nix self;

      devShells = forAll (pkgs: {
        default = pkgs.mkShell {
          packages = [
            pkgs.go
            pkgs.gopls
            pkgs.nodejs
          ];
        };
      });

      checks = forAll (pkgs: {
        # The build runs `go test ./...`.
        package = self.packages.${pkgs.stdenv.hostPlatform.system}.default;

        # The tests of the page's pure modules.
        page = pkgs.runCommand "carbonctl-page-tests" { nativeBuildInputs = [ pkgs.nodejs ]; } ''
          node --test ${./web}/*.test.mjs
          touch $out
        '';
      });

      formatter = forAll (pkgs: pkgs.nixfmt);
    };
}
