# Dauda

**Nix sandboxes for coding agents.** Define the boundary once, then let the agent work inside it.

> **Status** — Dauda is in the design stage. The `dam` commands below are proposed. There is no release to install yet.

A coding agent fixing a failing test needs room to edit files, run commands, and try again.
Giving it that freedom in one checkout should leave your other projects, personal files,
and credentials out of reach. Dauda aims to make those boundaries explicit before a
session starts.

The name comes from [다우다, a Jeju verb meaning “to build a stone wall”](https://www.yna.co.kr/view/AKR20230927160700056).
The command is `dam` (담), the wall itself.

## Background

Dauda grew out of two experiments, now archived.

- [claude-code-nix-sandbox](https://github.com/jhhuh/claude-code-nix-sandbox) explored
  Bubblewrap, systemd-nspawn, QEMU, persistent project state, and remote management.
- [opencode-nix-sandbox](https://github.com/jhhuh/opencode-nix-sandbox) adapted the
  Bubblewrap design for OpenCode and used [Numtide’s llm-agents.nix](https://github.com/numtide/llm-agents.nix)
  for agent packages.

Maintaining two wrappers meant porting the same fixes between repositories. In the
Claude project, the manager package also depended on the agent through the sandbox
wrapper. A CLI update could change the Nix store path of a long-running supervisor.

Dauda starts fresh with two goals. A sandbox improvement should benefit every agent,
and upgrading one agent should leave the sandbox, the manager, and running sessions alone.

## A planned workflow

From a project directory, choose an agent or open a shell to inspect its environment.

```sh
dam claude
dam opencode
dam codex
dam shell
```

Each agent gets its own instance by default. Two instances can work on the same
checkout, so edits to shared project files are visible to both. Sharing a running
environment or granting access to credentials should be an explicit choice.

```sh
dam list
dam enter demo-1      # Use an ID from dam list
dam stop demo-1
dam update opencode
dam rollback opencode
```

The plan is to pin the sandbox and agent packages independently. At launch, `dam`
will resolve the selected agent to a Nix store path and keep it alive for that
instance. An update or rollback changes what the next session launches. A running
session keeps its original version.

## Watching releases and renewing sessions

`dam watch` will run on the host and periodically check each agent’s official
release channel and the matching package in
[Numtide’s catalog](https://github.com/numtide/llm-agents.nix/tree/main/packages)
for the host platform. It will notify you when a release appears and again
when Numtide packages it, without repeating alerts on every poll. If a source
is unreachable, the watcher will show when it last succeeded and mark the
result as stale. `dam list` will show the latest known status for each instance
without waiting for a network request.

Four versions matter. **Official** is what the publisher released. **Numtide**
is what the selected Nix package offers. **Pinned** is what Dauda will launch
next. **Running** is what an instance started with.

For example, here is how one OpenCode session could change over time.

| Event | Official | Numtide | Pinned | Running | Status for `demo-1` |
| --- | --- | --- | --- | --- | --- |
| Upstream publishes a release | 2.7.0 | 2.6.7 | 2.6.7 | 2.6.7 | Waiting for Numtide |
| Numtide packages it | 2.7.0 | 2.7.0 | 2.6.7 | 2.6.7 | Update available |
| You run `dam update opencode` | 2.7.0 | 2.7.0 | 2.7.0 | 2.6.7 | Renewal available |
| You run `dam renew demo-1` | 2.7.0 | 2.7.0 | 2.7.0 | 2.7.0 | Current |

Release notices and renewal flags are independent. After an update or rollback,
Dauda will compare each instance’s actual Nix store path with its selected pin.
This catches rebuilds even when version numbers match. An unrelated change in
Numtide’s repository won’t flag a running session.

Watching never changes a pin or interrupts work. Renewal explicitly restarts the
selected instance with the pinned build. Project files and persistent state
survive, but in-memory work can be lost. Other instances keep running.

## Roadmap

1. **Build the local sandbox.** Start with unprivileged Bubblewrap on Linux. Test
   which files, environment variables, sockets, and network resources are reachable
   from inside a real session.
2. **Separate agents from the sandbox.** Give Claude Code, OpenCode, and Codex
   small adapters for startup, authentication, and configuration. Verify that changing
   an agent version leaves the sandbox’s Nix store path unchanged.
3. **Manage instances.** Separate persistent project state from live process state.
   Give each instance an ID and support listing, entering, and stopping it through
   `dam`. Add `dam doctor` to check an agent’s setup after upgrades.
4. **Watch releases and renew instances.** Add live notifications, per-instance
   renewal flags, and explicit renewal. Test packaging delays, failed checks,
   rollbacks, and two instances of the same agent running different builds.
5. **Extend the same interface.** Explore systemd-nspawn, QEMU, and remote sessions
   over SSH. Any future manager should use the same instance registry as the CLI.
