{ pkgs, agents }:
let
  inherit (pkgs) lib;
  baseTools = with pkgs; [
    bashInteractive
    bubblewrap
    coreutils
    gitMinimal
    gh
    openssh
    gnused
    gnugrep
    gawk
    findutils
    which
    diffutils
    patch
    ripgrep
    fd
    jq
    less
    file
    gnutar
    gzip
    bzip2
    xz
    zstd
    zip
    unzip
    curl
    wget
    rsync
    gnumake
    procps
    psmisc
    tree
    util-linux
    tmux
    nix
  ];
  devTools = with pkgs; [
    nodejs
    bun
    (python3.withPackages (ps: [ ps.pip ]))
    uv
    shellcheck
    shfmt
    vim
    strace
    bc
    htop
    lsof
    delta
    just
    graphviz
    parallel
    gnupg
    openssl
    sqlite
    yq-go
    gcc
    binutils
    pkg-config
    imagemagick
    pandoc
    poppler-utils
    dnsutils
    iputils
    netcat-gnu
    socat
    direnv
    entr
    watchexec
    hyperfine
    tokei
    cloc
    age
    sops
    nano
  ];
  # Chromium should never adopt the host browser profile, even on a
  # shared display. Leave D-Bus disconnected and retain its own sandbox.
  browser = pkgs.writeShellScriptBin "chromium" ''
    exec ${pkgs.chromium}/bin/chromium --user-data-dir="$CHROMIUM_USER_DATA_DIR" "$@"
  '';
  browserAlias = pkgs.writeShellScriptBin "chromium-browser" ''
    exec ${browser}/bin/chromium "$@"
  '';
  ldLibs = with pkgs; [
    stdenv.cc.cc.lib
    zlib
    openssl
    curl
    expat
    sqlite
    icu
    libxml2
    libuuid
  ];
  mkDam =
    {
      extraTools ? [ ],
      offline ? false,
    }:
    pkgs.buildGoModule {
      pname = "dauda";
      version = "0.1.0";
      src = lib.fileset.toSource {
        root = ../.;
        fileset = lib.fileset.unions [
          ../go.mod
          ../cmd
        ];
      };
      vendorHash = null;
      env.CGO_ENABLED = 0;
      subPackages = [ "cmd/dam" ];
      ldflags = [
        "-s"
        "-w"
        "-X=main.bwrap=${lib.getExe pkgs.bubblewrap}"
        "-X=main.tools=${lib.makeBinPath (baseTools ++ extraTools)}"
        "-X=main.caBundle=${pkgs.cacert}/etc/ssl/certs/ca-bundle.crt"
        "-X=main.nsenter=${lib.getExe' pkgs.util-linux "nsenter"}"
        "-X=main.nixBin=${pkgs.nix}/bin"
        "-X=main.nixSystem=${pkgs.stdenv.hostPlatform.system}"
        "-X=main.offline=${lib.boolToString offline}"
      ]
      ++ lib.optionals (extraTools != [ ]) [
        "-X=main.nixLD=${pkgs.nix-ld}/libexec/nix-ld"
        "-X=main.loader=${pkgs.stdenv.cc.bintools.dynamicLinker}"
        "-X=main.ldLibraries=${lib.makeLibraryPath ldLibs}"
      ];
      meta.mainProgram = "dam";
    };
  dam = mkDam { };
in
{
  inherit dam;
  default = dam;
  sandbox = dam;
  no-network = mkDam { offline = true; };
  dev = mkDam { extraTools = devTools; };
  desktop = mkDam {
    extraTools =
      devTools
      ++ (with pkgs; [
        browser
        browserAlias
        xclip
        wl-clipboard
      ]);
  };
  compat = pkgs.runCommand "dauda-compat" { meta.mainProgram = "dam"; } ''
    mkdir -p "$out/bin"
    for n in dam claude-sandbox opencode-sandbox opencode2-sandbox codex-sandbox; do
      ln -s ${dam}/bin/dam "$out/bin/$n"
    done
  '';
  inherit (agents)
    claude-code
    opencode
    opencode2
    codex
    ;
}
