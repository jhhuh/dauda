import Lean
import Approval

open Lean Dauda.Approval

-- Include the transitive dependencies of all public safety claims.
run_cmd do
  for proof in [``approved_iff, ``intent_iff, ``send_iff, ``failed_append,
                ``retry_only, ``interruption_unknown, ``at_most_once,
                ``send_audited, ``header_fixed, ``write_failure_freezes,
                ``frozen_no_send, ``broker_audit, ``final_stays_final,
                ``unknown_reconciled, ``revoke_approved, ``recovery_closes_approval,
                ``authorized_iff, ``same_grants_at_both_checks, ``retired_grant_blocks] do
    for ax in ← collectAxioms proof do
      unless [``propext, ``Classical.choice, ``Quot.sound].contains ax do
        throwError "{proof} depends on unexpected axiom {ax}"

namespace Example

/-- One adapter's public operation identity. The review UI resolves bodyRef
    to the exact immutable comment text. The audit never contains that text. -/
structure PostComment where
  account : Nat
  repository : Nat
  issue : Nat
  bodyRef : Nat
  deriving DecidableEq, Repr

def q : Request PostComment :=
  ⟨71, 2, ⟨3, 7, 2, 19⟩, ⟨6, 31, 42, 9⟩, 4, 10, 20⟩

def executor : Subject := ⟨15, 91, 1, 22⟩
def basis : Basis := ⟨1, 6, 31, 41, 51, executor⟩
def amir : Reviewer := ⟨5, 301, basis⟩
def sara : Reviewer := ⟨8, 302, { basis with reviewerGrant := 44 }⟩
def posted : Outcome := ⟨true, 801⟩

abbrev View := Authority PostComment

def authority (time : Nat) : View where
  issuer := 1
  revision := 6
  scope := q
  asOf := time
  executor := executor
  active
    | 31 => some (.holder q.subject)
    | 41 => some (.reviewer amir.person)
    | 51 => some (.executor executor)
    | _ => none

def replace (a : View) (id : Nat) (role : Option Role) : View :=
  { a with active := fun key => if key = id then role else a.active key }

def live (time : Nat) : Facts PostComment where
  now := time
  bound := some q
  authority := some (authority time)

def panel (choice : Choice := .approve) (actor : Reviewer := amir)
    (seen := q) (atTime := 11) : Facts PostComment :=
  { live 11 with panel := some ⟨actor, seen, choice, atTime⟩ }

def edits : List (String × Request PostComment) := [
  ("ID", { q with id := 72 }),
  ("requester", { q with requester := 9 }),
  ("principal", { q with subject.principal := 4 }),
  ("instance birth", { q with subject.instanceBirth := 8 }),
  ("generation", { q with subject.generation := 3 }),
  ("build", { q with subject.build := 20 }),
  ("account", { q with operation.account := 7 }),
  ("repository", { q with operation.repository := 32 }),
  ("issue", { q with operation.issue := 43 }),
  ("body", { q with operation.bodyRef := 10 }),
  ("policy", { q with policyRevision := 5 }),
  ("opening time", { q with openedAt := 9 }),
  ("expiry", { q with expiresAt := 21 })]

abbrev Row := Broker PostComment

def checkStep (name : String) (result : Row × Option Reviewer) (expected : Phase)
    (send : Option Reviewer := none) (header := q) : IO Row := do
  let (b, sent) := result
  if stage b.entries ≠ expected ∨ sent ≠ send ∨ b.request ≠ header then
    throw <| IO.userError s!"{name} failed. Phase {repr (stage b.entries)}, send {repr sent}"
  return b

def summary (e : Entry) : String :=
  match e.event with
  | .changed (.approved r) =>
    s!"Person {r.person} approved once, grant {r.basis.reviewerGrant}, evidence {r.evidenceRef}"
  | .changed (.intent r) => s!"Recorded intent and consumed person {r.person}'s approval"
  | .changed .unknown => "Response unavailable, outcome unknown"
  | .unchanged .duplicate => "Duplicate request, returned status without resending"
  | .changed (.finished result) =>
    let status := if result.succeeded then "success" else "failure"
    s!"Confirmed {status} with provider evidence {result.evidenceRef}"
  | _ => toString (repr e.event)

/-- The authority service can retire and reissue between two broker calls.
    First hold the revision fixed to test grant identity independently. -/
def reissued (a : View) : View :=
  replace (replace a 41 none) 42 (some (.reviewer amir.person))

def invalidViews : List (String × (View → View)) := [
  ("issuer", fun a => { a with issuer := 2 }),
  ("authority revision", fun a => { a with revision := 7 }),
  ("scope", fun a => { a with scope.operation.issue := 43 }),
  ("old snapshot", fun a => { a with asOf := 10 }),
  ("holder retired", fun a => replace a 31 none),
  ("executor retired", fun a => replace a 51 none),
  ("reissued to same reviewer", reissued),
  ("different reviewer", fun a => replace a 41 (some (.reviewer sara.person))),
  ("witness", fun a => replace a 41 (some (.witness amir.person))),
  ("manager", fun a => replace a 41 (some (.manager amir.person))),
  ("holder restart", fun a => replace a 31 (some (.holder { q.subject with instanceBirth := 8 }))),
  ("executor restart", fun a =>
    let next := { a.executor with instanceBirth := 92 }
    replace { a with executor := next } 51 (some (.executor next)))]

def authorityCases (start approved : Row) : IO Unit := do
  for (field, change) in invalidViews do
    let reviewFacts := { panel .approve with authority := some (change (authority 11)) }
    let dispatchFacts := { live 13 with authority := some (change (authority 13)) }
    let _ ← checkStep s!"changed {field} at review" (start.apply reviewFacts .review true) .pending
    let _ ← checkStep s!"changed {field} at dispatch"
      (approved.apply dispatchFacts .dispatch true) (.closed .roleLost)
  let _ ← checkStep "authority unavailable"
    (approved.apply { live 13 with authority := none } .dispatch true) (.closed .roleLost)
  -- Changing an unrelated grant does not affect any recorded dependency.
  let extra := replace (authority 13) 88 (some (.witness sara.person))
  let issued ← checkStep "unrelated grant"
    (approved.apply { live 13 with authority := some extra } .dispatch true) (.intent amir) (some amir)
  let late := { live 14 with authority := some (reissued (authority 14)) }
  let done ← checkStep "retirement after intent"
    (issued.apply late (.observe q posted) true) (.finished posted)
  if done.entries.take issued.entries.length ≠ issued.entries then
    throw <| IO.userError "retirement rewrote history"

  let next := { q with id := 72, openedAt := 14 }
  let reviewer := { amir with evidenceRef := 303, basis.reviewerGrant := 42, basis.revision := 8 }
  let replacement := fun t => { reissued (authority t) with revision := 8, scope := next }
  let fresh : Facts PostComment :=
    { now := 15
      bound := some next
      authority := some (replacement 15)
      panel := some ⟨reviewer, next, .approve, 15⟩ }
  let now := { fresh with now := 16, authority := some (replacement 16), panel := none }
  let some row := openRequest next true | throw <| IO.userError "missing new header"
  let _ ← checkStep "grant alone" (row.apply now .dispatch true) .pending none next
  let valid ← checkStep "new review" (row.apply fresh .review true) (.approved reviewer) none next
  let _ ← checkStep "new dispatch" (valid.apply now .dispatch true)
    (.intent reviewer) (some reviewer) next
  IO.println s!"Checked {invalidViews.length} authority changes at review and dispatch."
  IO.println "Grant 42 cannot revive the approval under grant 41. Fresh review succeeded."

def exercise : IO Unit := do
  if (openRequest q false).isSome then throw <| IO.userError "unrecorded request"
  let some start := openRequest q true | throw <| IO.userError "missing request"
  let pending ← checkStep "no implicit grant" (start.apply (live 10) .dispatch true) .pending
  let _ ← checkStep "no human" (pending.apply (live 11) .review true) .pending
  let _ ← checkStep "wrong person" (pending.apply (panel .approve sara) .review true) .pending
  let _ ← checkStep "old confirmation"
    (pending.apply (panel .approve amir q 10) .review true) .pending
  let denied ← checkStep "deny" (pending.apply (panel .deny) .review true) (.denied amir)
  let _ ← checkStep "later approval" (denied.apply (panel .approve) .review true) (.denied amir)
  let approved ← checkStep "approve" (start.apply (panel .approve) .review true) (.approved amir)
  authorityCases start approved
  let _ ← checkStep "review without authority"
    (approved.apply (panel .revoke sara) .review true) (.approved amir)
  let other := { panel .revoke sara with
    authority := some (replace (authority 11) 44 (some (.reviewer sara.person))) }
  let _ ← checkStep "different authorized reviewer"
    (approved.apply other .review true) (.revoked sara)
  for (field, edited) in edits do
    let _ ← checkStep s!"changed {field} at review"
      (start.apply (panel .approve amir edited) .review true) .pending
    let _ ← checkStep s!"changed {field} at dispatch"
      (approved.apply { live 12 with bound := some edited } .dispatch true) (.closed .invalidated)
    let conflict ← checkStep s!"changed {field} at retry"
      (approved.apply (live 12) (.retry edited) true) (.approved amir)
    if conflict.entries.getLast?.map Entry.event ≠ some (.unchanged .conflict) then
      throw <| IO.userError s!"unrecorded conflict on {field}"
    let impostor ← checkStep s!"mismatched binding on {field}"
      (approved.apply { live 12 with bound := some edited } (.retry q) true) (.approved amir)
    if impostor.entries.getLast?.map Entry.event ≠ some (.unchanged .conflict) then
      throw <| IO.userError s!"returned a receipt to a mismatched caller on {field}"
  IO.println s!"Checked {edits.length} independent changes at review, dispatch and retry."
  let revoked ← checkStep "revoke" (approved.apply (panel .revoke) .review true) (.revoked amir)
  let _ ← checkStep "revoked" (revoked.apply (live 12) .dispatch true) (.revoked amir)
  let _ ← checkStep "expired" (approved.apply (live 20) .dispatch true) (.closed .expired)
  let _ ← checkStep "instance gone"
    (approved.apply { live 12 with bound := none } .dispatch true) (.closed .invalidated)
  let lost := { live 12 with authority := some (replace (authority 12) 41 none) }
  let _ ← checkStep "role removed" (approved.apply lost .dispatch true) (.closed .roleLost)
  for (label, failure) in [
      ("write failed", approved.apply (live 12) .dispatch false),
      ("revocation write failed", approved.apply (panel .revoke) .review false),
      ("clock regressed", approved.apply (live 10) .dispatch true)] do
    let frozen ← checkStep label failure (.approved amir)
    if !frozen.frozen ∨ frozen.entries ≠ approved.entries then throw <| IO.userError label
    let _ ← checkStep "frozen" (frozen.apply (live 13) .dispatch true) (.approved amir)
    let _ ← checkStep "recovery" (frozen.apply (live 14) .interrupted true) (.closed .interrupted)
  let issued ← checkStep "consume" (approved.apply (live 12) .dispatch true) (.intent amir) (some amir)
  let _ ← checkStep "definitive failure"
    (issued.apply (live 13) (.observe q ⟨false, 802⟩) true) (.finished ⟨false, 802⟩)
  let _ ← checkStep "already consumed" (issued.apply (live 13) .dispatch true) (.intent amir)
  let late := { panel .revoke amir q 13 with now := 13 }
  let _ ← checkStep "late revoke" (issued.apply late .review true) (.intent amir)
  let unknown ← checkStep "lost response" (issued.apply (live 13) .interrupted true) .unknown
  let retry ← checkStep "duplicate" (unknown.apply (live 14) (.retry q) true) .unknown
  if retry.entries.getLast?.map Entry.event ≠ some (.unchanged .duplicate) then
    throw <| IO.userError "expected an exact retry to read the existing status"
  let _ ← checkStep "blind retry" (retry.apply (live 15) .dispatch true) .unknown
  let _ ← checkStep "wrong evidence"
    (retry.apply (live 16) (.observe { q with id := 72 } posted) true) .unknown
  let done ← checkStep "reconcile" (retry.apply (live 17) (.observe q posted) true) (.finished posted)
  let _ ← checkStep "finished" (done.apply (live 18) .dispatch true) (.finished posted)
  if intents done.entries ≠ 1 then throw <| IO.userError "expected one intent"
  IO.println s!"Offline example, request {q.id}, instance {q.subject.instanceBirth}, generation {q.subject.generation}"
  IO.println s!"  t={q.openedAt}  Requested a comment on issue {q.operation.issue}, body reference {q.operation.bodyRef}"
  for e in done.entries do
    IO.println s!"  t={e.atTime}  {summary e}"
  IO.println "All approval and audit scenarios passed."

end Example

def main : IO Unit := Example.exercise
