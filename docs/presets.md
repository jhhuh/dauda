# Resource presets

A preset adds resources to one launch. You can use the same preset with
different agents, or run several instances of one agent with different
presets. It doesn't replace the profile's executable or grant a project
authority to choose its own host access.

## Two instances of the same package

Save the following as `~/.config/dauda/presets/review.json`.

```json
{
  "schema": 1,
  "private": true,
  "grants": ["git"]
}
```

In one terminal run `dam opencode2 --preset review .`. In another run
`dam opencode2 --new .` in the same project. Open `dam ui` in a third
terminal. Select the OpenCode 2 package, then press **v** to visit each
instance. Both use the same agent pin. The first gets private agent state
and read-only host Git settings. The second uses the existing login.
Both can edit the project.

`dam list --json` gives each launch its own `id`, namespace, actual
`artifact`, optional `preset`, additional `packages` and `grants`.
Use `dam enter ID` or `dam stop ID` for a particular instance. A preset
always launches a fresh instance. You can also use `--new` without a preset.

The TUI runs launches in the foreground. In the **Instances** table press
**n** to open a new launch form in the selected project. Review access
again. In the form, press **c** to browse user presets. **←** and **→**
switch presets. Use **↑** and **↓** to read the settings, then **y** to
launch the reviewed configuration. **Esc** returns to the original form.
Edits to the preset apply when you next select it.

## Generate a preset with Nix

In a trusted personal flake you can choose extra packages and generate
the JSON file together. Here is a complete `flake.nix` for Linux.

```nix
{
  inputs.dauda.url = "github:jhhuh/dauda";
  inputs.nixpkgs.follows = "dauda/nixpkgs";

  outputs = { dauda, nixpkgs, ... }: {
    packages = nixpkgs.lib.genAttrs [ "x86_64-linux" "aarch64-linux" ] (
      system:
      let
        pkgs = nixpkgs.legacyPackages.${system};
      in {
        go-work = dauda.lib.mkPreset {
          inherit pkgs;
          private = true;
          grants = [ "git" ];
          extraPackages = [ pkgs.go ];
        };
      }
    );
  };
}
```

Build it with a persistent Nix out-link. Choose an unused name the first
time. Keep the flake and lock file in version control.

```sh
dir="${XDG_CONFIG_HOME:-$HOME/.config}/dauda/presets"
mkdir -p "$dir"
nix build .#go-work --out-link "$dir/go-work.json"
dam presets go-work
dam shell --preset go-work --no-network . -- -c 'go version'
dam opencode2 --preset go-work /path/to/project
```

Rebuild the same link to update the preset. Each live instance holds a
Nix garbage collection root for each extra package until the instance
ends. Package updates leave the agent pin, launcher and running instances
alone. Changes to a preset do not trigger agent renewal notices.

## What can be customized

Dauda reads `$XDG_CONFIG_HOME/dauda/presets/NAME.json`, falling back to
`~/.config/dauda/presets`. Names use up to 63 letters, digits, underscores,
periods and hyphens, starting with an ASCII letter or digit. Use one
preset per launch. Combine settings in Nix to reuse common options.

| JSON field | Meaning |
| --- | --- |
| `schema` | Required. Use `1`. All other fields are optional. |
| `private` | Use persistent agent state isolated by agent, profile, project and preset. Defaults to sharing the agent's host state. Bare shells are private. |
| `noNetwork` | Use a separate network namespace. Defaults to shared networking unless the launcher itself is offline. |
| `grants` | List of `git`, `gh-config`, `gh-token`, `ssh-agent`, `nix`, `display`, `audio` or `gpu`. Each corresponds to its [CLI flag](../README.md#the-boundary). |
| `env` | Names of exported host variables, for example `["MY_API_KEY"]`. Missing and reserved variables fail the launch. |
| `packages` | Ordered, trusted absolute Nix store outputs with a `bin` directory. In Nix pass derivations to `extraPackages` instead. |
| `shares` | Named files and directories. Each requires `name` and `path`. Set `writable` to `true` for write access. |

The Nix helper takes `pkgs`, `extraPackages` and the same optional
fields as JSON. It supplies `schema` and `packages`. Lists default to
empty. Selecting a named preset replaces the automatic workstation grants
in [generated aliases](../README.md#shell-aliases). An explicit `--workstation`
and a named preset are mutually exclusive. Positive command-line grants
add to the preset. Remove unwanted grants in the preset itself. The CLI
rejects attempts to remove a named preset grant with e.g. `--no-nix`.

`--no-shared` and `--no-network` always apply. Contradictions such as
`--agent-state` with a private preset, or `--nix` with an offline preset,
fail before launch. The [launch policy](policy.md) describes how Dauda
checks these rules.

The executable search order is the selected agent's `bin`, preset packages
in list order, [the launcher tools](../nix/packages.nix), then the sandbox's
persistent `~/.local/bin`. Individual agent wrappers can adjust their own
environment. The read-only Nix store remains visible. The PATH controls
command lookup and does not restrict which store files the agent can read.

## Share files without exposing the rest of the home directory

```json
{
  "schema": 1,
  "noNetwork": true,
  "private": true,
  "env": ["BUILD_LABEL"],
  "shares": [
    { "name": "spec", "path": "~/reference/spec.md" },
    { "name": "reports", "path": "~/build-reports", "writable": true }
  ]
}
```

For this example create the sources first, save the preset as `report.json`
and try it with a bare shell.

```sh
BUILD_LABEL=local dam shell --preset report . -- -ec '
  cat "$DAM_SHARES/spec"
  echo "$BUILD_LABEL" > "$DAM_SHARES/reports/label"
'
```

- `DAM_PRESET` identifies the selected preset. `DAM_SHARES` points to
  `/run/dauda/shares`. The guest sees names like `$DAM_SHARES/spec`.
  Sources stay at their original host paths.
- Use a clean absolute host path or `~/path`. Share names use the same
  syntax as preset names. The source must be a real regular file or
  directory. Symlinked paths, raw sockets, devices, the entire home,
  the current project, Dauda state and protected paths are rejected.
  The project is already shared read-write.
- A single-file share refers to the opened file. An atomic replacement
  on the host can leave the instance reading the previous file. A writable
  directory gives the agent the ability to modify or delete its contents.
- Review the entire contents of shared directories. Even a read-only
  directory can contain credentials and usable Unix sockets. Network
  isolation does not remove access to such sockets.
- Keep the configuration directory and its symlink targets under your
  control. Never put secret values in JSON, flake source or Nix outputs.
  Forward selected names only. The CLI, TUI and instance record omit
  variable values. Programs in the instance can read and use those values.
- There are no script hooks, arbitrary Bubblewrap arguments or automatic
  project presets. The desktop bus, keyring and private SSH directory
  are not built-in grants. Use `ssh-agent` to explicitly forward a signing
  socket or `gh-token` to forward GitHub token variables.
