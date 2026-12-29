# Dauda

**Nix sandboxes for coding agents.** Run Claude Code, OpenCode, OpenCode 2 or
Codex in a project directory with a separate home, process tree and tool PATH.
The command is `dam` (담, a wall). The name comes from
[다우다, a Jeju verb meaning “to build a stone wall”](https://www.yna.co.kr/view/AKR20230927160700056).

Dauda is an early Linux CLI for local, interactive development. You need Nix
with flakes, unprivileged user namespaces and a recent Linux kernel.
The flake targets `x86_64-linux` and `aarch64-linux`.

> **Before starting** — Dauda gives the agent write access to the project
> **and its existing host login, settings and history**. Networking is shared.
> Use `--private` for separate agent state. Use `--no-network` to isolate the
> network namespace. Review [the boundary](#the-boundary) before sharing credentials.

## Quick start

```sh
nix run github:jhhuh/dauda -- doctor
nix profile install github:jhhuh/dauda
cd /path/to/project
dam claude
dam opencode
dam opencode2
dam codex
dam shell
```

Run one command at a time. The first launch of an agent builds or fetches
the corresponding package from [Numtide’s catalog](https://github.com/numtide/llm-agents.nix)
and pins its exact Nix output. Subsequent launches use the pin. The agent
on your global PATH is irrelevant. The `dam` package installs only `dam`.
The bare shell has no selected agent and doesn't fetch one.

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
Dauda validates it before switching. `dam rollback codex` swaps the current
and previous selections. Each live instance holds its own GC root, even
after multiple profile changes. `dam list` compares store paths, so a rebuild
with an unchanged version can still show **renewal available**.

An external supervisor can use `dam realize AGENT --json --out-link PATH`
to retain a separate GC root. Choose a new link name. The provisional JSON
contract contains `schema` (currently 1), `storePath` (the absolute package
output) and `executable` (relative to that output, e.g. `bin/codex`).
The recipient owns that link and decides when to adopt the package.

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
codex --remote "$(dam endpoint ID)"
```

This example runs the client on the host. Install a compatible Codex CLI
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
| Claude Code | `~/.claude` or `CLAUDE_CONFIG_DIR`. A copy of `~/.claude.json` seeds the temporary home. Replacements stay inside. |
| OpenCode and OpenCode 2 | `opencode` under the XDG config, data and state directories. Both versions can use the same database. |
| Codex | `~/.codex` or `CODEX_HOME`, including auth, history and config |
| Shell | No agent state unless you request an agent's `--shell` |

`--private` replaces the above mounts with persistent state per project,
agent and profile. It also skips automatic forwarding of Claude's
`ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN` and `ANTHROPIC_BASE_URL` and
Codex's `OPENAI_API_KEY`, `CODEX_API_KEY` and `OPENAI_BASE_URL`.
Dauda starts with a clean environment. Use `--env NAME` for an additional
exported variable, e.g. `--env OPENAI_API_KEY` for OpenCode.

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
```

The native checks build the launcher and compatibility names and check
independence from the agent catalog. The smoke test uses real user namespaces,
disposable homes, dummy credentials, local clients and all four agent packages.
It sends no model requests.

## Background and plans

Dauda grew out of [claude-code-nix-sandbox](https://github.com/jhhuh/claude-code-nix-sandbox)
and [opencode-nix-sandbox](https://github.com/jhhuh/opencode-nix-sandbox).
Maintaining two wrappers meant porting the same fixes between repositories.
Bundling the running agent into a manager could also change its store path on
an unrelated upgrade. Dauda keeps agent selection separate from the launcher.

The current implementation covers the local Bubblewrap workflow.
[Release watching and renewal](docs/roadmap.md), systemd integration, remote
management, containers and VM backends remain future work.
