# On-demand approval for brokered actions

**Proposed protocol.** [The Lean model](../policy/Approval.lean) and an
[offline example](../policy/ApprovalTests.lean) run today. The installed
`dam` has no approval panel, credential broker or persistent action journal.
Existing [launch grants](policy.md) such as `--gh-token` still expose the
requested resources directly.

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
The fixed part is the approval and audit protocol. There is no permanent
per-service checklist of granted credentials.

## Who may decide

1. The host broker derives the requester and instance from a private
   channel bound to that instance. It checks hard limits before offering
   a request. An offline sandbox cannot acquire internet access by asking
   for a network operation.
2. The broker records a unique request ID, principal, instance birth and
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
4. The person approves once or denies. An authorized person can revoke
   before dispatch. The broker rechecks the live binding, time window,
   policy and the approver's authority immediately before committing the
   intent. A changed account, build, instance generation or policy revision
   prevents use of the old approval.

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
| Human decision | Record the person, confirmation evidence reference, time and choice. Keep denials and rejected attempts. |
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

The example uses only synthetic inputs. It changes each of 12 fields
independently, checks unauthorized and stale reviews, simulates a failed
revocation write and follows a lost response through reconciliation.

| Lean result | Property |
| --- | --- |
| `approved_iff` | Only a matching, fresh, authorized panel decision can approve a pending request. |
| `broker_audit` | Every dispatch has an earlier recorded approval, a current binding and role check, and a newly appended intent. |
| `at_most_once` | A serialized history contains at most one intent. |
| `retry_only`, `final_stays_final` | Retries have no effect on permissions. Denial, revocation, closure and confirmed outcomes are final. |
| `write_failure_freezes`, `frozen_no_send` | A failed append freezes dispatch. |
| `interruption_unknown`, `unknown_reconciled` | An unresolved attempt becomes unknown on interruption. Only a matching verified observation can complete it. |

The proofs assume a trusted broker, a unique immutable header per request ID,
an accurate clock and live identity, authentic reviewer and provider evidence,
faithful action identities, and serialized durable storage. They do not verify
an operating system login, a database, network delivery or secrecy of an
adapter's chosen representation. Those need independent implementation tests.
