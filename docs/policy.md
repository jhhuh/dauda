# How Dauda combines launch permissions

A preset and a command can each ask for access. For example, a preset
with `"grants": ["ssh-agent"]` conflicts with `--no-network`. Dauda
rejects that launch. A private preset with `"grants": ["git"]` is valid.
The agent gets separate state and read-only access to the host Git config.

The [resource flags](../cmd/dam/workstation.go) expand `--workstation`
and `--shared` before the launch check. A fine-grained flag such as
`--no-ssh-agent` overrides the bundle in either order. Opposing explicit
choices are rejected. Optional workstation sockets are omitted when
unavailable or offline. Explicit socket requests still pass through the
ordinary conflict check. `dam aliases --explain` previews that expansion.

[Access.lean](../policy/Access.lean) defines the decision for new
sandboxes. The [Go planner](../cmd/dam/access.go) uses the
[generated request types](../cmd/dam/access_generated.go). The launcher
runs Go alone. Building `dam` and running `go test` both work from the
checked-in files without a Lean installation or a separate repository.

## What Lean checks

This page covers permissions selected at launch. The separate
[on-demand approval proposal](approval.md) models how a trusted person
could approve one exact operation during a session.

- Either input can request private agent state. An explicit request to
  share the agent directory then causes rejection. The CLI expresses
  this through `--agent-state` or the `--shared` bundle.
- Either input or the `no-network` launcher can require offline mode.
  Offline requests conflict with `nix`, `ssh-agent`, `display` and `audio`.
- An accepted plan includes exactly the grants requested by at least one
  input. The remaining four grants are `git`, `gh-token`, `gh-config` and
  `gpu`. They combine independently of offline mode.
- Checking the command first, then applying the preset and checking once
  more before launch gives the same decision and permissions as a single
  check of the combined request. The proof is `staged_exact`.

These are proofs about the Lean decision function. The Go implementation
is tested against that function. A valid plan can still fail at launch,
for example if a requested SSH agent socket is missing.

**Scope matters.** Private mode separates agent state and skips automatic
credential forwarding. Explicit grants, environment variables and file
shares can still expose credentials. A directory shared into an offline
sandbox may contain host sockets. The model excludes paths, variable
names and values, package selection, joining an existing session and
Linux enforcement. Bundle expansion, resource availability and automatic
provider variables are covered by Go and sandbox tests, outside the Lean
decision function. See [the sandbox boundary](../README.md#the-boundary)
and [resource presets](presets.md).

## How Go and Lean stay in sync

[Generate.lean](../policy/Generate.lean) reads the structure fields from
Lean and writes the Go declarations and two decision tables. A row is a
command request and a column is a preset request. Both count from zero.
Each cell contains the resulting decimal mask or `-` for rejection.

| Table under `cmd/dam/testdata` | Rows × columns | Bits in order, starting at zero |
| --- | --- | --- |
| `access.txt` | 256 × 64 | Private state, offline, Nix, SSH agent, display, audio. The row also encodes forced offline and explicit host state. |
| `local_grants.txt` | 16 × 16 | Git, GitHub token, GitHub config, GPU |

The `tables_exact` theorem proves that the two results compose. This keeps
the tables small while [the Go tests](../cmd/dam/access_test.go) check
all 4,194,304 combinations against both the direct and staged planners.
The tests also run each table separately through the CLI parser and JSON
preset reader, and check the recorded names for all 256 grant sets.

## Changing the policy

1. Edit `policy/Access.lean` and its proofs. If you add a grant, update
   the table encoding, the independent Go test decoder and the name binding
   in `grantFlags`. Review the actual resource forwarding separately.
2. Regenerate the Go declarations and tables, then review the diff.
3. Update the Go planner and run the checks. Commit the generated files
   alongside the policy.

```sh
nix develop .#policy -c bash policy/generate --write
nix develop .#policy -c bash policy/generate --check
nix develop -c go test -count=1 -v -run '^TestPolicy' ./cmd/dam
nix develop -c nix flake check
nix develop -c python3 -B tests/smoke.py
```

The `policy` flake check compiles the proofs with warnings treated as
errors, checks their axiom dependencies, regenerates into a temporary
directory and compares the results with the checked-in files before
running the Go policy tests. The Linux smoke test exercises real
Bubblewrap launches separately using disposable homes and dummy credentials.
