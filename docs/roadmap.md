# Proposed features

The [CLI](../README.md) already supports per-agent pins, release checks,
optional profile upgrades, rollback and renewal notices. The policies below
describe future work. Dauda currently leaves all live instances running.

The core workflow stays on one Linux machine. Service integration, remote
systems and additional sandbox backends are optional. The proposed
[approval workflow](approval.md#on-one-machine) also supports a local
design with no central management service.

## Watching releases and renewing sessions

Four versions matter. **Official** is what the publisher released. **Numtide**
is what the selected Nix package offers. **Pinned** is what Dauda will launch
next. **Running** is what an instance started with.

For example, here is how one OpenCode session could change over time.
The last row uses a proposed command.

| Event | Official | Numtide | Pinned | Running | Status for `demo-1` |
| --- | --- | --- | --- | --- | --- |
| Upstream publishes a release | 2.7.0 | 2.6.7 | 2.6.7 | 2.6.7 | Waiting for Numtide |
| Numtide packages it | 2.7.0 | 2.7.0 | 2.6.7 | 2.6.7 | Update available |
| You run `dam update opencode` | 2.7.0 | 2.7.0 | 2.7.0 | 2.6.7 | Renewal available |
| You run `dam renew demo-1` | 2.7.0 | 2.7.0 | 2.7.0 | 2.7.0 | Current |

Release notices and renewal flags are independent. After an update or rollback,
Dauda compares each instance’s actual Nix store path with its selected pin.
This catches rebuilds even when version numbers match. An unrelated change in
Numtide’s repository won't flag a running session.

### Service integration and idle renewal

A future systemd user unit could keep the foreground watcher active during
login. The package policy for each profile would remain separate from the
renewal policy for each session. In particular, enabling automatic upgrades
would still leave every live instance on manual renewal by default.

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
