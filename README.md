# Dauda

**Nix sandboxes for coding agents.** Run Claude Code, OpenCode, OpenCode 2 or
Codex in a project directory with a separate home, process tree and tool PATH.
The command is `dam` (담, a wall). The name comes from
[다우다, a Jeju verb meaning “to build a stone wall”](https://www.yna.co.kr/view/AKR20230927160700056).

Dauda is a standalone CLI for everyday coding on one Linux machine.
You can manage agent packages, start sandboxes and use the dashboard
without deploying a management service. Package downloads, release
checks and hosted model calls still use the network.

Dauda is in early development. You need Nix with flakes, unprivileged
user namespaces and a recent Linux kernel. The flake targets `x86_64-linux`
and `aarch64-linux`.

> **Before starting** — Dauda gives the agent write access to the project
> **and its existing host login, settings and history**. Networking is shared.
> Use `--no-shared` (also `--private`) for separate agent state. Use
> `--no-network` to isolate the network namespace. [Generated aliases](#shell-aliases)
> also share workstation resources by default, including the Nix daemon and
> SSH agent when available. Review [the boundary](#the-boundary) first.

## Quick start

```sh
nix run github:jhhuh/dauda -- doctor
nix profile install github:jhhuh/dauda
cd /path/to/project
dam ui
dam claude
dam opencode2
dam codex
dam shell
```

Run one command at a time. The first launch of an agent builds or fetches
the corresponding package from [Numtide’s catalog](https://github.com/numtide/llm-agents.nix)
and pins its exact Nix output. Subsequent launches use the pin. The agent
on your global PATH is irrelevant. The `dam` package installs only `dam`.
The bare shell has no selected agent and doesn't fetch one.
`dam opencode` and `dam opencode2` have independent pins. Both packages
may provide OpenCode 2.

Put Dauda flags **before** the project. Use `--` to pass arguments unchanged
to the agent. The project defaults to the current directory.

```sh
dam claude --tmux --nix --git ./project -- --continue
dam opencode2 --private ./project
dam codex --private --no-network . -- --version
dam codex --shell . -- -c 'pwd; command -v codex'
dam shell --no-network
```

For standard OpenCode 2 packages the interactive command uses
[`--standalone`](https://opencode.ai/docs/cli/) so work runs under this
sandbox's selected build. An explicit upstream `--server` selects a different server.
Dauda sets `OPENCODE_DISABLE_AUTOUPDATE=true`. For Claude Code it sets
[`DISABLE_UPDATES=1`, `DISABLE_AUTOUPDATER=1` and `FORCE_AUTOUPDATE_PLUGINS=0`](https://code.claude.com/docs/en/env-vars)
to keep CLI upgrades with Dauda and avoid forcing plugin refreshes. Agent
settings, plugins and histories in shared state remain writable.

## Terminal dashboard

Run **`dam ui`** in a project, or pass its path as the launch directory.
`dam dashboard` and `dam tui` open the same view.

```sh
dam ui
dam ui --profile trial ~/src/app
dam ui --watch                    # check releases on startup and every 30 minutes
dam ui --once                     # plain text, also used when piped
```

The dashboard reads local sessions, package pins and cached release data
every second. It starts on all profiles. Press **p** to cycle through them.
Opening the dashboard alone makes no network requests. **r** and `--watch`
run release checks on the host, without changing any pin.

| Key | Action |
| --- | --- |
| **Tab**, **1**, **2** | Switch tables, jump to instances or jump to packages |
| **↑ ↓** or **j k** | Select a row. **g** and **G** jump to the first and last rows. |
| **Enter** on an instance | Open Bash in that sandbox. Exit the shell to return. |
| **Enter** on a package | Review a new launch in the chosen project, then press Enter to start. |
| **v** | Visit a package's instances across projects. Repeat to cycle. |
| **n** | Start another instance. From an instance row, use its project, agent, profile and current pin. |
| **c** in a launch form | Review [resource presets](#resource-presets). Choose with ←/→, scroll with ↑/↓, then press **y** to start. |
| **s** | Open the launch form for a bare shell. |
| **i** | Inspect a session or pin, including grants, release checks and Codex connection details. |
| **r** | Refresh publisher and Numtide versions. A `*` marks a stale value. |
| **u**, **b** | Update or roll back the selected package in its profile. |
| **x** | Stop the selected sandbox and all its processes. |
| **?**, **Esc**, **q** | Show help, cancel or quit. |

The launch form offers private agent state, network isolation, read-only Git
settings, the Nix daemon, shell mode and tmux. It uses a fresh namespace.
The dashboard returns when the foreground program exits. A new agent pin
applies to future launches. Updates, rollbacks and stops require **y** to
confirm. An update uses the exact Numtide revision shown when available
and otherwise offers to fetch the latest package.

One package can have many live instances, including several in the same
project. The **Instances** table shows their unique IDs. **LIVE** counts all
instances for the agent and profile, including older builds awaiting renewal.
Press **i** on a package to see their IDs and projects. Press **i** on an
instance to inspect its actual build, preset, extra packages and grants.
**n** preserves private and offline settings. Select optional grants and
presets again. A new instance starts from the current pin.

## Resource presets

A **profile** chooses the agent build. A **preset** chooses additional tools,
permissions and host resources for a launch. Each launch with a preset starts
a **new instance**. You can run two presets against the same pin.

Save a JSON file at `~/.config/dauda/presets/work.json` (or use
`$XDG_CONFIG_HOME/dauda/presets` when configured). For example, to read
Git settings and an existing `~/reference` directory, use

```json
{
  "schema": 1,
  "grants": ["git"],
  "shares": [{ "name": "docs", "path": "~/reference" }]
}
```

```sh
dam presets                      # list names
dam presets work                 # inspect settings without launching
dam opencode2 --preset work .    # reads /run/dauda/shares/docs
dam codex --profile trial --preset work --private .
dam shell --preset work . -- -c 'ls "$DAM_SHARES/docs"'
```

Dauda only uses explicitly selected presets. It never searches a checkout
for a configuration file or evaluates a project flake on launch.
Treat presets as trusted user configuration. Keep secrets out of them.
For Nix packages, generate the same JSON using
[`dauda.lib.mkPreset`](docs/presets.md#generate-a-preset-with-nix).
See [preset fields, examples and access rules](docs/presets.md).

## Shell aliases

**For trusted projects.** Running `dam aliases bash` now emits
`alias claude='dam claude --workstation --shared --new --'` and corresponding
aliases for OpenCode, OpenCode 2 and Codex. An existing shell startup line
that regenerates aliases picks up this change next time it runs.
Use `dam aliases bash --no-workstation` to keep the previous access defaults.
Direct launches such as `dam codex` still default to `--no-workstation --shared`.

| Bundle | Equivalent individual flags | Effect |
| --- | --- | --- |
| `--workstation` | `--git --gh-config --nix --ssh-agent --display --audio --gpu` | Use available development and desktop resources. |
| `--no-workstation` | `--no-git --no-gh-config --no-nix --no-ssh-agent --no-display --no-audio --no-gpu` | Start without automatic host resource grants. |
| `--shared` | `--agent-state --provider-env` | Reuse the selected agent's writable login, history and settings, and forward supported provider variables. Also spelled `--host-state`. |
| `--no-shared` | `--no-agent-state --no-provider-env` | Use separate persistent agent state and skip automatic provider variables. Also spelled `--private`. |

Choose one setting from each pair. Individual flags override a bundle in
either order. Opposing explicit flags such as `--nix --no-nix` are an error.
The bundles apply identically to all four agents. The project remains
writable. Networking stays shared unless you use `--no-network`.

```bash
dam aliases --explain                    # expanded commands on this machine
dam aliases --explain --no-display codex # inspect an opt-out
dam claude --workstation --no-ssh-agent .
dam opencode2 --no-workstation --git .
dam codex --no-shared --provider-env .   # private files, provider variables on
```

`--explain` prints shell comments so previewing a setup cannot launch an agent.
The regular generator prints portable definitions. Each launch checks the
current sockets and GPU. Unavailable resources are skipped. An explicit
service flag such as `--ssh-agent` requires that service. Offline launches
omit automatic Nix, SSH, display and audio forwarding. Explicit requests
for these sockets conflict with offline mode.

**Credentials can still be in files.** `--no-provider-env` alone keeps
saved credentials accessible in shared state. In a generated alias,
`--no-shared` alone keeps workstation grants, including GitHub configuration
and SSH signing access.
`--gh-token` is always opt-in. For fewer host resources use both
`--no-workstation --no-shared`. See [the boundary](#the-boundary).

### Install aliases in a shell

To use familiar commands like `claude`, `opencode`, `opencode2` and `codex`
inside Dauda, preview the definitions with `dam aliases bash` (or choose
`zsh`, `fish` or `sh`). Dauda only prints shell code. Choose **one** of the
following lines and put it in the indicated file **after** setting up PATH
for `dam`. You can also paste the line into a terminal for just that shell.

**Bash** · `~/.bashrc`

```bash
eval "$(dam aliases bash)"
```

**Zsh** · `~/.zshrc`

```zsh
source <(dam aliases zsh)
```

**Fish** · `~/.config/fish/config.fish`

```fish
dam aliases fish | source
```

For POSIX sh use `eval "$(dam aliases sh)"` in the interactive startup file.
Open a new shell to load saved changes. `claude --continue` runs in the
current directory and forwards `--continue` to Claude. Put opt-outs on
`dam aliases` when generating definitions. After alias expansion, everything
you type goes to the agent. For one launch with different access, use
`dam claude` directly.

To shadow a subset, name the agents after the options. These Bash examples
select a separate profile, bypass an alias once, and remove the aliases.

```bash
eval "$(dam aliases bash --no-nix --no-ssh-agent claude codex)"
eval "$(dam aliases bash --no-workstation --no-shared --profile trial opencode2)"
eval "$(dam aliases bash --preset work opencode2)"
command codex --version
eval "$(dam aliases bash --undo opencode2 codex)"
```

Use `--undo` with your shell's loading command to remove definitions from
the current session. Remove the startup line as well for a permanent change.
Aliases replace matching names in that shell. They leave your installed
tools and Nix profiles alone.

Workstation aliases also emit `--new` so repeated invocations can run side
by side. Pass `--no-new` when generating them to use [primary instance
rules](#live-sessions). The `--workstation` flag itself only selects
resources. A named `--preset` replaces automatic workstation defaults and
always starts a fresh instance. Inspect its settings with `dam presets NAME`.

## Independent agent profiles

Each Dauda profile selects one package per agent. The default profile is
`default`. Use a second profile to try another build alongside your usual
one. The profile controls the package. Add `--private` to separate its state too.

```sh
dam update opencode2 --profile trial
dam opencode2 --profile trial --private ./project
dam doctor --profile trial
dam realize opencode2 --profile trial --json
```

`dam update AGENT` refreshes that selection from Numtide. To choose a precise
build, pass `--rev` with a full Numtide Git commit or `--from` with a trusted
Nix installable. For example, use the versions from Dauda's `flake.lock` with

```sh
dam update claude --from github:jhhuh/dauda#claude-code
dam update opencode --from github:jhhuh/dauda#opencode
dam update opencode2 --from github:jhhuh/dauda#opencode2
dam update codex --from github:jhhuh/dauda#codex
```

A custom installable must have the matching executable under `bin/`.
Before switching or exporting a pin, Dauda checks that the executable and
every link on its path stay within Nix store outputs. Relative links and
absolute links to other outputs work. A link through a mutable host profile
is rejected even if it currently resolves back into the store.

`dam rollback codex` swaps the current and previous selections. Each live
instance holds its own GC root, even after multiple profile changes.
`dam list` compares store paths, so a rebuild with an unchanged version
can still show **renewal available**.

An external supervisor can use `dam realize AGENT --json --out-link PATH`
to retain a separate GC root. Choose a new link name. The provisional JSON
contract contains `schema` (currently 1), `storePath` (the absolute package
output) and `executable` (relative to that output, e.g. `bin/codex`).
The recipient owns that link and decides when to adopt the package.

## Release checks

```sh
dam watch --once                       # all agents in the default profile
dam watch opencode2 --profile trial   # keep watching in the foreground
dam watch codex --once --json          # one JSON object per agent
```

`dam watch` compares **official**, **Numtide**, **pinned** and **running**
versions. It prints the first result and then changes every 30 minutes.
Use `--interval 1h` to adjust the polling period (minimum five minutes).
No service starts on install or launch. The watcher runs on the host,
including when watching a sandbox with `--no-network`.

| Agent | Publisher channel |
| --- | --- |
| Claude Code | [`@anthropic-ai/claude-code` on npm](https://www.npmjs.com/package/@anthropic-ai/claude-code) |
| OpenCode | [Latest GitHub release](https://github.com/anomalyco/opencode/releases/latest) |
| OpenCode 2 | [`@opencode/cli` on npm](https://www.npmjs.com/package/@opencode/cli) |
| Codex | [`@openai/codex` on npm](https://www.npmjs.com/package/@openai/codex) |

Each check reads the npm `latest` tags or GitHub release and evaluates the
current [Numtide](https://github.com/numtide/llm-agents.nix) revision for your
platform. A failed check keeps the last successful value and marks it stale.
`--once` exits with an error if a source or requested upgrade failed.
`dam list` uses cached release information without making network calls. Cached
results expire after 24 hours. The renewal flag always compares local store paths.

### Optional automatic upgrades

```sh
dam update opencode2 --profile trial
dam watch opencode2 --profile trial --auto-upgrade
```

This requires one agent and an explicit profile with an existing selection.
Dauda builds the exact Numtide revision it checked and validates the output
before switching the pin. It only upgrades to a higher numeric release
at or below the publisher's version when both sources are fresh. Downgrades,
custom output names and same-version rebuilds require a manual update.
`dam rollback opencode2 --profile trial` pauses automatic upgrades until
the next successful manual `dam update` for that selection.

**Running processes stay on their original builds.** Start with `--new` for a
separate session or exit cleanly and relaunch when you're ready.

## Live sessions

A primary sandbox is keyed by agent, profile and canonical project path.
Repeating a launch can start a second process in that namespace. The first
process owns its lifetime. When it exits, all processes in that instance exit.
An updated pin takes effect on the next **new** instance.

```sh
dam list
dam list --json
dam enter ID                     # open bash inside the running instance
dam claude --enter ./project     # by agent and project
dam claude --new ./project       # independent namespace, same project files
dam opencode2 --new .            # repeat in another terminal for another instance
dam stop ID                      # immediately terminates this instance
dam claude --stop ./project
```

Replace `ID` with an ID from `dam list`. Use `--new` to change permissions
while an instance is running. A session with extra grants requires explicit
entry. `--tmux` runs the command in an in-sandbox tmux session for the lifetime
of the foreground launcher. Save work before stopping or detaching.
There is no automatic restart or background manager.

## Codex app-server

For a client that starts a subprocess, use `dam codex --stdio /path/to/project`.
It runs `codex app-server --listen stdio://` with stdout reserved for the protocol.
For a separate terminal client, start a foreground server in one terminal.

```sh
dam codex --server /path/to/project
```

Use the instance ID printed on stderr in another terminal.

```sh
dam list
command codex --remote "$(dam endpoint ID)"
```

The `command` prefix bypasses the sandbox alias for the host client.
Install a compatible Codex CLI
separately. The server runs in a fresh sandbox and accepts connections over
a per-instance Unix socket. No TCP listener is required. Treat access to the
socket as access to the session, including its credentials and writable files.
Both transports are experimental upstream. See the
[Codex app-server protocol](https://developers.openai.com/codex/app-server/).

## The boundary

Dauda runs unprivileged Bubblewrap with a separate user, mount, PID, IPC and
UTS namespace. The project keeps its absolute path. The sandbox sees a
read-only `/nix/store`, including other packages and store-resident data,
a small set of system files, its own `/proc` and `/dev`, and fresh `/tmp`
and `/run`. Other host processes and the rest of the home directory are hidden.
Files inside a project, including ignored files, Git hooks, sockets and
credentials, are accessible to the agent.

| Default writable agent state | Locations on the host |
| --- | --- |
| Claude Code | `~/.claude` or `CLAUDE_CONFIG_DIR`. With the default host layout a copy of `~/.claude.json` seeds the temporary home. Replacements stay inside. |
| OpenCode and OpenCode 2 | `opencode` under the XDG config, data and state directories. Both versions can use the same database. |
| Codex | `~/.codex` or `CODEX_HOME`, including auth, history and config |
| Shell | No agent state unless you request an agent's `--shell` |

`--no-agent-state` replaces these mounts with persistent state per project,
agent, profile and preset. With the default shared bundle, provider variables
still pass through when you disable only the agent directory. For Claude,
private and custom directories keep
account metadata in `$CLAUDE_CONFIG_DIR/.claude.json` alongside the other
state. `--no-provider-env` separately skips automatic forwarding of Claude's
`ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN` and `ANTHROPIC_BASE_URL` and
Codex's `OPENAI_API_KEY`, `CODEX_API_KEY` and `OPENAI_BASE_URL`.
Dauda starts with a clean environment. Use `--env NAME` for an additional
exported variable, e.g. `--env OPENAI_API_KEY` for OpenCode.

Sharing history alone cannot guarantee credential isolation. On Linux,
[Claude's saved login](https://code.claude.com/docs/en/authentication)
and [session transcripts](https://code.claude.com/docs/en/how-claude-code-works)
normally live under the same `~/.claude` tree. A transcript can itself
contain secrets from past commands or file reads. To provide context
without sharing agent state, use `--no-shared` with a
[read-only share](docs/presets.md#share-files-without-exposing-the-rest-of-the-home-directory)
of a reviewed summary.

| Optional access | What it grants |
| --- | --- |
| `--nix` | Access to the host Nix daemon. A trusted Nix user can exercise extensive host privileges. |
| `--git` | Read-only host Git configuration, which can itself contain secrets or external commands |
| `--ssh-agent` | SSH agent socket and read-only known hosts. A client can request signatures. No private key directory is mounted. |
| `--gh-token`, `--gh-config` | GitHub token variables or read-only GitHub CLI configuration, separately |
| `--display`, `--audio`, `--gpu` | Local Wayland/X11, PipeWire/PulseAudio or GPU access. Only use these with trusted projects. |

Shared networking includes host loopback and local services. `--no-network`
creates a private network namespace and rejects daemon, SSH agent, display and
audio forwarding. Host-side package resolution can still fetch packages.
Unix sockets in directories you share can still reach host processes.
No D-Bus, keyring or general home mount is added. This is a development
sandbox on a shared kernel. Use a VM for hostile code.

State lives under `$XDG_STATE_HOME/dauda`, defaulting to `~/.local/state/dauda`.
The `profiles` directory stores pins, `instances` tracks running namespaces, and
`projects` holds private data, cache, local tools and browser profiles.
`--new` creates fresh namespaces but retains those persistent directories.
Named presets partition private state, browser profiles, caches and local
tools by preset name. Instances using the same project, agent, profile,
state mode and preset can share that storage. The host login remains
shared unless you request private state.
Nothing is automatically added to the project.

## Flake outputs

| Output | Contents |
| --- | --- |
| default, `dam`, `sandbox` | Launcher, Bubblewrap and basic shell, Git, network and Nix tools |
| `no-network` | Same CLI, always with a private network namespace for new sandboxes |
| `dev` | Extra developer tools including Node, Bun, Python with pip, uv, GCC and nix-ld |
| `desktop` | Developer tools plus Chromium and clipboard tools. Use `--display` for a local GUI. |
| `compat` | Basic launcher plus `claude-sandbox`, `opencode-sandbox`, `opencode2-sandbox` and `codex-sandbox` command names |
| `claude-code`, `opencode`, `opencode2`, `codex` | Individual upstream CLI packages for pinning or direct, unsandboxed use |

Install one launcher variant. `nix profile install github:jhhuh/dauda#desktop`
still adds only `dam` to the host PATH. The `compat` names can conflict with
the old wrappers. Their flag syntax is supported with Dauda's access policy.

## Development

```sh
nix develop -c go test ./...
nix develop -c nix flake check
nix develop -c nix flake check --all-systems --no-build
nix develop -c python3 tests/smoke.py
nix develop -c python3 -B tests/dashboard.py
```

The native checks build the launcher and compatibility names, check
independence from the agent catalog and exercise the generated shell aliases
and Nix presets. The [launch policy check](docs/policy.md) verifies the
Lean 4 proofs, regenerates the Go request types and test data, and compares
the Go planner with the specification for every combination of fixed
permissions. The independent [approval check](docs/approval.md) exercises a
proposed protocol for human decisions and audit records. Lean is confined
to these checks and the `policy` development shell.

The dashboard test uses a disposable tmux server. The smoke test uses real
user namespaces, disposable homes, dummy credentials, local clients and all
four agent packages. It sends no model requests.

## Background and plans

Dauda is an independent offshoot of **Hopf** at **Moduli Labs**.
The projects share ideas about isolation and authorization. You can
build, test and run Dauda without Hopf infrastructure.

Dauda's Bubblewrap implementation draws on
[claude-code-nix-sandbox](https://github.com/jhhuh/claude-code-nix-sandbox)
and [opencode-nix-sandbox](https://github.com/jhhuh/opencode-nix-sandbox).
Maintaining two wrappers meant porting the same fixes between repositories.
Bundling the running agent into a manager could also change its store path on
an unrelated upgrade. Dauda keeps agent selection separate from the launcher.

The current implementation covers the local Bubblewrap workflow and release checks.
[On-demand approval of brokered actions](docs/approval.md),
[idle renewal and service integration](docs/roadmap.md), remote management,
containers and VM backends remain future work.
