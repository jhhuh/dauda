# Proposed features

These are planned features. See the [README](../README.md) for commands you can run today.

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

## Other possible extensions

- Manage long-running services and remote sessions over SSH.
- Explore systemd-nspawn and QEMU for stronger isolation.
- Keep package identity, persistent workspace state and live process generation independent.
