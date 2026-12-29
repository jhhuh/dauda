# Build a data file with references to the chosen tools. There is no
# dependency on the launcher or agent catalog in either direction.
{
  pkgs,
  private ? false,
  noNetwork ? false,
  grants ? [ ],
  env ? [ ],
  shares ? [ ],
  extraPackages ? [ ],
}:
pkgs.writeText "dauda-preset.json" (
  builtins.toJSON {
    schema = 1;
    inherit
      private
      noNetwork
      grants
      env
      shares
      ;
    packages = map (pkg: toString (pkgs.lib.getBin pkg)) extraPackages;
  }
)
