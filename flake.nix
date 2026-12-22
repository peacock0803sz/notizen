{
  description = "notizen; a simple note-taking CLI";

  inputs = {
    flake-parts.url = "github:hercules-ci/flake-parts";
    nixpkgs.url = "github:NixOS/nixpkgs/nixpkgs-unstable";
    git-hooks = {
      url = "github:cachix/git-hooks.nix";
      inputs.nixpkgs.follows = "nixpkgs";
    };
  };

  outputs = inputs@{ flake-parts, ... }:
    flake-parts.lib.mkFlake { inherit inputs; } {
      imports = [
        # To import an internal flake module: ./other.nix
        # To import an external flake module:
        #   1. Add foo to inputs
        #   2. Add foo as a parameter to the outputs function
        #   3. Add here: foo.flakeModule

        inputs.git-hooks.flakeModule
      ];
      systems = [ "x86_64-linux" "aarch64-linux" "aarch64-darwin" "x86_64-darwin" ];
      perSystem = { config, self', inputs', pkgs, system, ... }: {
        # Per-system attributes can be defined here. The self' and inputs'
        # module parameters provide easy access to attributes of the same
        # system.

        pre-commit.settings.hooks = {
          golangci-lint.enable = true;
          gofumpt = {
            enable = true;
            entry = "${pkgs.gofumpt}/bin/gofumpt -w";
            types = [ "go" ];
          };
        };

        # golangci-lint type-checks, so it needs the Go module dependencies,
        # which the Nix build sandbox cannot download. Skip it in `nix flake
        # check` only: the local git hook and the CI lint job still run it.
        pre-commit.check.enable = false;
        checks.pre-commit = config.pre-commit.settings.run.overrideAttrs {
          SKIP = "golangci-lint";
        };

        # Equivalent to  inputs'.nixpkgs.legacyPackages.hello;
        devShells.default = pkgs.mkShell {
          inputsFrom = [ config.pre-commit.devShell ];
          packages = with pkgs; [
            go
            golangci-lint
            gofumpt
          ];
        };

      };
      flake = {
        # The usual flake attributes can be defined here, including system-
        # agnostic ones like nixosModule and system-enumerating ones, although
        # those are more easily expressed in perSystem.
      };
    };
}
