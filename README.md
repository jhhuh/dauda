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
and upgrading one agent should require no rebuild of the sandbox or manager.
You decide when running sessions switch versions.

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

### Automatic upgrades and idle renewal

By default, `dam watch` will only notify you. An optional systemd user service
(`dam-watch.service`) will keep watching in the background during your login
session. You can configure two decisions independently.

1. **Which packages may update?** Opt in per agent and name a dedicated
   [Nix profile](https://nix.dev/manual/nix/stable/command-ref/new-cli/nix3-profile-upgrade.html).
   Dauda will build and check the selected Numtide package before switching that
   profile. If the check fails, the previous generation stays active. A manual
   rollback puts automatic upgrades on hold until you resume them.
2. **When may a running instance switch?** Choose a renewal policy per instance.
   It applies whenever the selected profile changes, including after a manual update.

| Renewal policy | What happens after a profile change |
| --- | --- |
| `manual` (default) | Show **Renewal available** until you run `dam renew <id>` or stop the instance. |
| `idle` | Renew after a configurable idle period, optionally within a maintenance window. |
| `immediate` | Restart as soon as the new build is active. Reserve this for explicitly disposable workers because it can interrupt a task. |

For example, you could auto-upgrade OpenCode in a work profile, keep your
interactive session on manual renewal, and let a background worker move to
the same build after ten idle minutes.

**A quiet terminal can still be busy.** For idle renewal, the agent adapter must
confirm that work has finished, no tool or child job is running, no approval or
input is pending, and the session can be resumed. New activity resets the idle
timer. Dauda will briefly pause incoming tasks and recheck before restarting.
If it cannot confirm readiness, it will leave the instance running and show
the reason in `dam list`. Waiting longer will never force a restart.

Queued renewals follow the profile’s current build. If a rollback restores the
build already running, the queue entry clears. Renewal preserves project files
and persistent state. Unsaved in-memory work can be lost. Other instances keep running.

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
4. **Watch releases and renew instances.** Start with notifications and manual
   renewal. Add the user service, per-profile upgrades, and idle scheduling.
   Test packaging delays, failed upgrades, rollbacks, instances running different
   builds, and work arriving just before a queued restart.
5. **Extend the same interface.** Explore systemd-nspawn, QEMU, and remote sessions
   over SSH. Any future manager should use the same instance registry as the CLI.
