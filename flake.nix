{
  description = "Dauda — local sandboxes for coding agents";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixpkgs-unstable";
  inputs.llm-agents.url = "github:numtide/llm-agents.nix";

  outputs =
    {
      self,
      nixpkgs,
      llm-agents,
    }:
    let
      systems = [
        "x86_64-linux"
        "aarch64-linux"
      ];
      each = nixpkgs.lib.genAttrs systems;
      packages =
        system:
        import ./nix/packages.nix {
          pkgs = nixpkgs.legacyPackages.${system};
          agents = llm-agents.packages.${system};
        };
    in
    {
      packages = each packages;
      checks = each (
        system:
        let
          p = packages system;
          pkgs = nixpkgs.legacyPackages.${system};
          alternate = import ./nix/packages.nix {
            inherit pkgs;
            agents = { };
          };
        in
        {
          inherit (p) dam compat no-network;
          aliases =
            pkgs.runCommand "check-dam-aliases"
              {
                nativeBuildInputs = with pkgs; [
                  bashInteractive
                  zsh
                  fish
                  python3
                ];
              }
              ''
                python3 ${./tests/aliases.py} ${p.dam}/bin/dam
                touch "$out"
              '';
          independent =
            assert p.dam.outPath == alternate.dam.outPath;
            pkgs.runCommand "check-agent-independence" { } ''
              test ! -e ${p.dam}/bin/codex
              touch "$out"
            '';
          fixture = pkgs.writeShellScriptBin "opencode2" ''
            printf 'fixture\n'
            printf '<%s>\n' "$@"
          '';
        }
      );
      devShells = each (
        system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
        in
        {
          default = pkgs.mkShell {
            packages = with pkgs; [
              go
              gitMinimal
              curl
              bashInteractive
              zsh
              fish
              gh
              jq
              bubblewrap
              util-linux
              nixfmt
              shellcheck
              tmux
              (python3.withPackages (ps: [ ps.websockets ]))
              strace
              ripgrep
            ];
          };
        }
      );
    };
}
