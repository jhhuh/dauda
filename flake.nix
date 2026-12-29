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
      policyTools =
        pkgs: with pkgs; [
          lean4
          go
          diffutils
        ];
      packages =
        system:
        import ./nix/packages.nix {
          pkgs = nixpkgs.legacyPackages.${system};
          agents = llm-agents.packages.${system};
        };
    in
    {
      lib.mkPreset = import ./nix/preset.nix;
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
          fixture = pkgs.writeShellScriptBin "opencode2" ''
            printf 'fixture\n'
            printf '<%s>\n' "$@"
          '';
          preset = self.lib.mkPreset {
            inherit pkgs;
            private = true;
            noNetwork = true;
            grants = [ "git" ];
            extraPackages = [ fixture ];
            env = [ "SAMPLE" ];
          };
        in
        {
          inherit (p) dam compat no-network;
          inherit fixture preset;
          approval =
            let
              src = pkgs.lib.fileset.toSource {
                root = ./.;
                fileset = pkgs.lib.fileset.unions [
                  ./policy/Approval.lean
                  ./policy/ApprovalTests.lean
                  ./policy/check-approval
                ];
              };
            in
            pkgs.runCommand "check-dam-approval" { nativeBuildInputs = [ pkgs.lean4 ]; } ''
              export HOME="$TMPDIR"
              cd ${src}
              bash policy/check-approval
              touch "$out"
            '';
          policy =
            let
              src = pkgs.lib.fileset.toSource {
                root = ./.;
                fileset = pkgs.lib.fileset.unions [
                  ./policy/Access.lean
                  ./policy/Generate.lean
                  ./policy/generate
                  ./cmd
                  ./go.mod
                ];
              };
            in
            pkgs.runCommand "check-dam-policy" { nativeBuildInputs = policyTools pkgs; } ''
              export HOME="$TMPDIR" CGO_ENABLED=0 GOPROXY=off GOTOOLCHAIN=local
              cd ${src}
              bash policy/generate --check
              go test -v -count=1 -run '^TestPolicy' ./cmd/dam
              touch "$out"
            '';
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
          preset-check = pkgs.runCommand "check-dam-preset" { nativeBuildInputs = [ pkgs.jq ]; } ''
            export HOME="$TMPDIR/home"
            mkdir -p "$HOME/.config/dauda/presets"
            ln -s ${preset} "$HOME/.config/dauda/presets/trial.json"
            test "$(${p.dam}/bin/dam presets)" = trial
            ${p.dam}/bin/dam presets trial | jq -e --arg path "${fixture}" '
              .schema == 1 and .private and .noNetwork and .packages == [$path] and
              .grants == ["git"] and .env == ["SAMPLE"]
            '
            touch "$out"
          '';
        }
      );
      devShells = each (
        system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
        in
        {
          policy = pkgs.mkShell {
            packages = policyTools pkgs;
          };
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
