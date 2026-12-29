# On-demand approval for brokered actions

**Proposed protocol.** [The Lean model](../policy/Approval.lean) and an
[offline example](../policy/ApprovalTests.lean) run today. The installed
`dam` has no approval panel, credential broker or persistent action journal.
Existing [launch grants](policy.md) such as `--gh-token` still expose the
requested resources directly.

## On one machine

The proposed approval flow should work on the same Linux machine as
`dam`. The authority provider is the part of the trusted host software
that checks grants. It can read protected local records. The reviewer
can confirm through a local panel outside the sandbox. Neither step
requires a central service or a particular infrastructure provider.

For example, a local broker could order grant changes and dispatch
intents in one transaction log. It would check the current grants and
commit the intent in the same transaction, then contact the requested
service. If the broker or the approval record is unavailable, the
operation stays blocked. Dauda must never fall back to passing the raw
credential to the agent. Ordinary launches without brokered actions
remain independent of this flow.

## What the person approves

Suppose OpenCode asks to post a comment on a private issue. A trusted
control panel outside the sandbox would show a review like this.

```text
Request 71                                   Expires in 9 seconds
OpenCode 2      instance 7      generation 2      build 19
GitHub          work account    example/project   issue #42
Post one comment visible to repository readers

    The Linux build passed. I will check the ARM build next.

[ Deny ]   [ Approve once ]
```

The panel shows the exact text, audience, destination and account from
the broker's frozen request. Agent-supplied explanations are untrusted.
The reviewer can inspect the requesting principal, project, immutable build
and policy revision. A change to the comment or audience requires a fresh
request. Nothing in a preset, project file, model response or terminal
prompt can approve it.

The same procedure can cover other operations. A provider adapter defines
the meaning of the operation, the full review display, its immutable
identity and how to execute it. For example, a model call needs a provider,
account, model, input identity, data destination and usage bound. An
unrecognized operation cannot be approved through a generic URL prompt.
The fixed part is the approval and audit protocol. A preset can describe
what to request. It cannot issue a grant or supply the human decision.

## Granting authority and approving an action

The authority provider decides who may hold, approve or execute an
operation. A person with a separate management right can issue and retire
grants there. The provider records the manager, scope, affected identity,
grant ID, validity and order of those decisions. Dauda consumes a current
view of those grants. It has no grant administration commands.

| Decision | Effect |
| --- | --- |
| Issue a grant | Make someone eligible for a role within its scope. Each operation still needs human approval. |
| Approve once | Permit at most one dispatch for the exact reviewed request. |
| Withdraw approval | Close this request before dispatch. Other requests and the reviewer's grants remain unchanged. |
| Retire a grant | Permanently invalidate its ID for future use, including undispatched approvals relying on it. |

For example, a person approves request 71 under grant 41. The manager
retires 41 and gives that same person grant 42 with identical scope.
The old approval cannot authorize dispatch, even if the broker did not
observe the interval between grants. A fresh request and decision may
use grant 42. If the original intent committed first, the retirement
does not undo it or rewrite the audit.

The request records who asked and the exact sandbox instance that would
exercise the right. The human decision and dispatch intent record the
issuer, applicable authority revision, the three grant IDs for the holder,
reviewer and executor, and the executor's process identity. A restarted
process has a new identity even if its executable and PID match. A witness
may attest to an event. Neither witnessing nor managing grants gives a
person the right to approve that event.

The broker must check that same set of grants at review and again in
the serialized decision that commits the intent. The provider orders
retirements against this commit. A cached role check or matching timestamp
alone cannot establish that ordering. An unavailable provider blocks
dispatch. An unrelated grant change that leaves the applicable revision
and all dependencies intact does not invalidate the review.

## Who may decide

1. The host broker derives the requester and instance from a private
   channel bound to that instance. It checks hard limits before offering
   a request. An offline sandbox cannot acquire internet access by asking
   for a network operation.
2. The broker records a unique request ID, requester, holder, instance birth and
   generation, build, operation, policy revision, opening time and deadline.
   The adapter binds all material parameters, including the exact account
   and resource. Keep any sensitive body outside the audit in protected
   storage under an immutable reference. Resolve that same reference for
   review and execution. Fail closed on missing or changed content.
3. A separate host control panel reads this record from the broker. The
   broker identifies the person through an authenticated host session,
   checks current authority for the operation and requires a fresh,
   uncached confirmation bound to this request and decision. A submitted
   user name, possession of a request ID or access to the agent's terminal
   is insufficient. If nobody responds, the request expires.
4. The person approves once or denies. An authorized person can withdraw
   the approval before dispatch. The broker rechecks the live binding, time
   window, policy and grants. A changed account, build, instance generation
   or policy revision prevents use of the old approval.

Only the trusted broker should hold the service credential. Isolate it
under a separate OS identity and keep its approval channel inaccessible
from the guest. A protected launch must also exclude raw credentials in
host login directories, configuration, variable forwarding and other
shares. Broker approval cannot restrict a token already readable by the
agent.

## The audit is part of execution

Use a durable, append-only history for each request ID. Keep it outside
the sandbox, independent of the instance directory and available after
the instance exits. Serialize decisions against the latest committed
history. Concurrent commands must compare and append atomically. A stale
writer must reload before evaluating the operation again.

| Recorded event | Meaning for the broker |
| --- | --- |
| Request opened | A durable request exists. No permission yet. |
| Human decision | Record the person, grant references, confirmation evidence reference, time and choice. Keep denials and rejected attempts. |
| Intent committed | Atomically consume the approval and record the intent. Only this successful append may authorize a single outbound attempt. |
| Outcome confirmed | Keep the success or definitive failure and an evidence reference bound to this request. |
| Outcome unknown | The request may have reached the provider. Reconcile against independent evidence. Never automatically resend. |
| Duplicate or conflict | A matching live caller can retrieve status. A changed binding or action conflicts. Neither can trigger another attempt. |

The intent commit is the cutoff for revocation. A later revocation cannot
undo an external action. A crash after the commit but before network I/O
still leaves uncertainty. This protocol bounds dispatch attempts per
request. Providers can have their own delivery semantics.

If an append fails or time moves backwards, freeze the writer. After a
restart or uncertain commit, fence the old writer, recover the actual
durable history and record an interruption before accepting more work.
Unspent approvals close. An unresolved intent becomes unknown. If the
audit cannot be recovered, leave the action blocked. A retry of the
original agent input must not silently mint a second approved operation.

Store safe operation references, the ordered decisions, evidence and
outcomes. Never log access tokens, approval challenges, request headers,
raw bodies or returned private data. Limit who can inspect the audit and
define retention for records and referenced evidence. Provide an
independently protected copy if host tampering is in scope. See OWASP's
[transaction authorization guidance](https://cheatsheetseries.owasp.org/cheatsheets/Transaction_Authorization_Cheat_Sheet.html)
and [logging guidance](https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html).

## Run the model

```sh
nix develop .#policy -c bash policy/check-approval
nix develop -c nix flake check
```

The example uses only synthetic inputs. It varies 13 request fields and
12 aspects of authority independently. It checks grant replacement,
simulates a failed withdrawal write and follows a lost response through
reconciliation.

| Lean result | Property |
| --- | --- |
| `approved_iff` | Only a matching, fresh, authorized panel decision can approve a pending request. |
| `same_grants_at_both_checks` | The same holder, reviewer and executor grants for the exact request support approval and dispatch. |
| `retired_grant_blocks` | Removing any required grant ID blocks the old approval, even if other IDs remain active. |
| `broker_audit` | Every dispatch has an earlier recorded approval, a current binding and role check, and a newly appended intent. |
| `at_most_once` | A serialized history contains at most one intent. |
| `retry_only`, `final_stays_final` | Retries have no effect on permissions. Denial, revocation, closure and confirmed outcomes are final. |
| `write_failure_freezes`, `frozen_no_send` | A failed append freezes dispatch. |
| `interruption_unknown`, `unknown_reconciled` | An unresolved attempt becomes unknown on interruption. Only a matching verified observation can complete it. |

The model takes the authority provider's snapshot as trusted input.
The provider must never reuse grant IDs within an issuer. It must return
only active grants scoped to the request and serialize changes with
dispatch. Grant administration and its audit belong to that provider.

The proofs also assume a trusted broker, a unique immutable header per
request ID, an accurate clock and live identity, authentic reviewer and
provider evidence, faithful action identities and serialized durable
storage. They do not verify an operating system login, a database, network
delivery or secrecy of an adapter's chosen representation. Those need
independent implementation tests.
