import Std

/-!
A proposed host broker, independent of Dauda's current launch flags.

One durable row per immutable request ID. The row header is the original
request. The ordered entries are the audit and the only source of state.
Each attempt is serialized against the latest committed row. Only a new,
durably recorded intent may cause the broker to call an adapter.

Op is an adapter's exact, audit-safe action identity, including account,
destination, scope and a reference to immutable parameters. No list of
providers or grants is built into this protocol.
-/
namespace Dauda.Approval

structure Subject where
  principal : Nat
  instanceBirth : Nat
  generation : Nat
  build : Nat
  deriving DecidableEq, Repr

structure Request (Op : Type) where
  id : Nat
  subject : Subject
  operation : Op
  policyRevision : Nat
  openedAt : Nat
  expiresAt : Nat
  deriving DecidableEq, Repr

/-- A public reference to independently verified human authentication.
    This contains neither a bearer credential nor a reusable proof. -/
structure Reviewer where
  person : Nat
  evidenceRef : Nat
  deriving DecidableEq, Repr

inductive Choice where
  | approve | deny | revoke
  deriving DecidableEq, Repr

/-- Provided only by the trusted human confirmation channel. -/
structure Confirmation (Op : Type) where
  reviewer : Reviewer
  reviewed : Request Op
  choice : Choice
  confirmedAt : Nat
  deriving DecidableEq, Repr

/-- Fresh broker observations. The bound request is reconstructed from
    live identity, current policy and the exact proposed operation.
    A dead instance or a forbidden operation has no binding. -/
structure Facts (Op : Type) where
  now : Nat
  bound : Option (Request Op)
  authorized : Nat → Request Op → Bool
  panel : Option (Confirmation Op) := none

/-- A definitive, checked provider outcome. A timeout is never a failure receipt. -/
structure Outcome where
  succeeded : Bool
  evidenceRef : Nat
  deriving DecidableEq, Repr

inductive Stop where
  | expired | invalidated | roleLost | interrupted
  deriving DecidableEq, Repr

inductive Phase where
  | pending
  | approved (byWhom : Reviewer)
  | denied (byWhom : Reviewer)
  | revoked (byWhom : Reviewer)
  | closed (why : Stop)
  | intent (byWhom : Reviewer)
  | unknown
  | finished (result : Outcome)
  deriving DecidableEq, Repr

/-- Only retry is a sandbox input. The other operations belong to
    the trusted panel, broker and outcome verifier. -/
inductive Command (Op : Type) where
  | retry (candidate : Request Op)
  | review
  | dispatch
  | check
  | interrupted
  | observe (forRequest : Request Op) (result : Outcome)
  deriving DecidableEq, Repr

inductive Notice where
  | duplicate | conflict | noConfirmation | staleConfirmation | wrongReviewer
  | wrongPhase | stillValid
  deriving DecidableEq, Repr

inductive Event where
  | changed (to : Phase)
  | unchanged (why : Notice)
  deriving DecidableEq, Repr

/-- Record the attempted action even when the actor lacks permission.
    Only the broker can supply a reviewer identity or a provider receipt. -/
inductive Attempt where
  | retry | review (actor : Option (Reviewer × Choice)) | dispatch | check
  | interrupted | observe
  deriving DecidableEq, Repr

structure Entry where
  atTime : Nat
  attempt : Attempt
  event : Event
  deriving DecidableEq, Repr

variable {Op : Type}

def attempt (f : Facts Op) : Command Op → Attempt
  | .retry _ => .retry
  | .review => .review (f.panel.map fun c => (c.reviewer, c.choice))
  | .dispatch => .dispatch
  | .check => .check
  | .interrupted => .interrupted
  | .observe .. => .observe

def Event.next (p : Phase) : Event → Phase
  | .unchanged _ => p
  | .changed target => target

def stage (log : List Entry) : Phase :=
  log.foldl (fun p e => e.event.next p) .pending

@[simp] theorem stage_append (log : List Entry) (e : Entry) :
    stage (log ++ [e]) = e.event.next (stage log) := by
  simp [stage]

def Event.send : Event → Option Reviewer
  | .changed (.intent person) => some person
  | _ => none

def Phase.spent : Phase → Bool
  | .intent _ | .unknown | .finished _ => true
  | _ => false

variable [DecidableEq Op]

def stale (q : Request Op) (f : Facts Op) : Option Stop :=
  if f.now < q.openedAt ∨ f.bound ≠ some q then some .invalidated
  else if q.expiresAt ≤ f.now then some .expired
  else none

def review (q : Request Op) (f : Facts Op) (p : Phase) : Event :=
  match f.panel with
  | none => .unchanged .noConfirmation
  | some c =>
    if c.reviewed ≠ q ∨ c.confirmedAt ≠ f.now then .unchanged .staleConfirmation
    else if !f.authorized c.reviewer.person q then .unchanged .wrongReviewer
    else match p, c.choice with
      | .pending, .approve => .changed (.approved c.reviewer)
      | .pending, .deny => .changed (.denied c.reviewer)
      | .pending, .revoke | .approved _, .revoke => .changed (.revoked c.reviewer)
      | _, _ => .unchanged .wrongPhase

def whileOpen (q : Request Op) (f : Facts Op) (p : Phase) (next : Event) : Event :=
  let checked := match stale q f with
    | some reason => Event.changed (.closed reason)
    | none => next
  match p with
  | .pending => checked
  | .approved r =>
    if f.authorized r.person q then checked else .changed (.closed .roleLost)
  | _ => .unchanged .wrongPhase

def decide (q : Request Op) (f : Facts Op) (p : Phase) : Command Op → Event
  | .retry candidate =>
    if candidate = q ∧ f.bound = some q then .unchanged .duplicate else .unchanged .conflict
  | .observe target result =>
    if target ≠ q then .unchanged .conflict
    else match p with
      | .intent _ | .unknown => .changed (.finished result)
      | _ => .unchanged .wrongPhase
  | .interrupted =>
    match p with
    | .intent _ => .changed .unknown
    | .pending | .approved _ => .changed (.closed .interrupted)
    | _ => .unchanged .wrongPhase
  | .review => whileOpen q f p (review q f p)
  | .check => whileOpen q f p (.unchanged .stillValid)
  | .dispatch => whileOpen q f p (match p with
    | .approved r => .changed (.intent r)
    | _ => .unchanged .wrongPhase)

/-- The trusted store reports whether its conditional append committed.
    A failed append issues no dispatch. The send output is ephemeral.
    Reading the journal can recover status, never a new send instruction. -/
structure Commit where
  log : List Entry
  send : Option Reviewer
  deriving DecidableEq, Repr

def step (q : Request Op) (log : List Entry) (f : Facts Op) (cmd : Command Op)
    (persisted : Bool) : Commit :=
  let e := decide q f (stage log) cmd
  if persisted then ⟨log ++ [⟨f.now, attempt f cmd, e⟩], e.send⟩
  else ⟨log, none⟩

variable {q : Request Op} {p : Phase} {cmd : Command Op} {f : Facts Op}
  {r : Reviewer} {log : List Entry} {saved : Bool}

def current (q : Request Op) (f : Facts Op) : Prop :=
  f.bound = some q ∧ q.openedAt ≤ f.now ∧ f.now < q.expiresAt

theorem fresh_iff : stale q f = none ↔ current q f := by
  unfold stale current
  split <;> simp <;> grind

theorem approved_iff : decide q f p cmd = .changed (.approved r) ↔
    cmd = .review ∧ p = .pending ∧ current q f ∧
    f.panel = some ⟨r, q, .approve, f.now⟩ ∧ f.authorized r.person q = true := by
  cases cmd <;> cases p <;> simp [decide, whileOpen, review, ← fresh_iff] <;>
    grind [cases Confirmation]

theorem intent_iff : decide q f p cmd = .changed (.intent r) ↔
    cmd = .dispatch ∧ p = .approved r ∧ current q f ∧ f.authorized r.person q = true := by
  cases cmd <;> cases p <;> simp [decide, whileOpen, review, ← fresh_iff] <;> grind

theorem send_event {e : Event} : e.send = some r ↔ e = .changed (.intent r) := by
  cases e with
  | unchanged => simp [Event.send]
  | changed target => cases target <;> simp [Event.send]

/-- No append, no dispatch. No vote or old receipt can substitute for dispatch. -/
theorem send_iff : (step q log f cmd saved).send = some r ↔
    saved = true ∧ cmd = .dispatch ∧ stage log = .approved r ∧ current q f ∧
    f.authorized r.person q = true := by
  cases saved <;> simp [step, send_event, intent_iff]

theorem failed_append (q : Request Op) (log : List Entry) (f : Facts Op) (cmd : Command Op) :
    step q log f cmd false = ⟨log, none⟩ := by rfl

theorem retry_only (q candidate : Request Op) (log : List Entry) (f : Facts Op) :
    step q log f (.retry candidate) true =
      ⟨log ++ [⟨f.now, .retry, .unchanged
        (if candidate = q ∧ f.bound = some q then .duplicate else .conflict)⟩], none⟩ := by
  by_cases h : candidate = q ∧ f.bound = some q <;>
    simp only [step, decide, attempt, ite_true] <;> grind [Event.send]

theorem interruption_unknown (h : stage log = .intent r) (f : Facts Op) :
    stage (step q log f .interrupted true).log = .unknown ∧
    (step q log f .interrupted true).send = none := by
  simp [step, decide, h, attempt, Event.send, Event.next]

/-- A history starts after the host recorded the request header. -/
inductive History (q : Request Op) : List Entry → Prop where
  | start : History q []
  | extend {log : List Entry} (h : History q log) (f : Facts Op) (cmd : Command Op) (saved : Bool) :
      History q (step q log f cmd saved).log

/-- Count committed dispatch intents, including those with lost outcomes. -/
def intents (log : List Entry) : Nat := log.countP (fun e => e.event.send.isSome)

private theorem spent_next (q : Request Op) (f : Facts Op) (p : Phase) (cmd : Command Op) :
    let e := decide q f p cmd
    p.spent.toNat + e.send.isSome.toNat = (e.next p).spent.toNat := by
  cases cmd <;> cases p <;>
    simp [decide, whileOpen, review, Event.next, Event.send, Phase.spent] <;>
    grind [Event.next, Event.send, Phase.spent]

theorem intents_exact (h : History q log) :
    intents log = (stage log).spent.toNat := by
  induction h with
  | start => rfl
  | @extend log _ f cmd saved ih =>
    cases saved with
    | false => exact ih
    | true =>
      simp only [step, ite_true, stage_append, intents, List.countP_append] at ih ⊢
      rw [ih, ← spent_next q f (stage log) cmd]
      simp only [List.countP_singleton]
      cases (decide q f (stage log) cmd).send.isSome <;> rfl

theorem at_most_once (h : History q log) : intents log ≤ 1 := by
  rw [intents_exact h]
  cases (stage log).spent <;> decide

/-- The audit can identify the exact authenticated review preceding an intent. -/
def recordedApproval (q : Request Op) (log : List Entry) (r : Reviewer) : Prop :=
  ∃ seen : Facts Op, current q seen ∧
    seen.panel = some ⟨r, q, .approve, seen.now⟩ ∧
    seen.authorized r.person q = true ∧
    ⟨seen.now, .review (some (r, .approve)), .changed (.approved r)⟩ ∈ log

theorem approved_history (h : History q log) (hp : stage log = .approved r) :
    recordedApproval q log r := by
  induction h with
  | start => cases hp
  | @extend log _ f cmd saved ih =>
    cases saved with
    | false => exact ih hp
    | true =>
      simp only [step, ite_true, stage_append] at hp ⊢
      generalize he : decide q f (stage log) cmd = event at hp ⊢
      cases event with
      | unchanged why =>
        obtain ⟨seen, hc, hd, ha, mem⟩ := ih hp
        exact ⟨seen, hc, hd, ha, List.mem_append_left _ mem⟩
      | changed to =>
        change to = .approved r at hp
        subst to
        obtain ⟨rfl, _, hc, hd, ha⟩ := approved_iff.mp he
        exact ⟨f, hc, hd, ha, by simp [attempt, hd]⟩

theorem send_audited (h : History q log) (sent : (step q log f cmd saved).send = some r) :
    recordedApproval q log r ∧ intents log = 0 ∧
    (step q log f cmd saved).log = log ++ [⟨f.now, .dispatch, .changed (.intent r)⟩] := by
  obtain ⟨rfl, rfl, hp, hc, ha⟩ := send_iff.mp sent
  refine ⟨approved_history h hp, by rw [intents_exact h, hp]; rfl, ?_⟩
  have event : decide q f (stage log) .dispatch = .changed (.intent r) :=
    intent_iff.mpr ⟨rfl, hp, hc, ha⟩
  simp [step, attempt, event]

/-- The broker holds the request header and proof of a serialized history
    together. A failed append freezes this writer until a recovery entry is
    recorded. Recovery closes outstanding approvals and never resends. -/
structure Broker (Op : Type) [DecidableEq Op] where
  request : Request Op
  entries : List Entry
  history : History request entries
  frozen : Bool

def openRequest (q : Request Op) (persisted : Bool) : Option (Broker Op) :=
  if persisted then some ⟨q, [], .start, false⟩ else none

def Broker.canAppend (b : Broker Op) (f : Facts Op) (cmd : Command Op) : Bool :=
  let lastTime := b.entries.getLast?.map Entry.atTime |>.getD b.request.openedAt
  Decidable.decide (lastTime ≤ f.now) && (!b.frozen || Decidable.decide (cmd = .interrupted))

def Broker.apply (b : Broker Op) (f : Facts Op) (cmd : Command Op)
    (persisted : Bool) : Broker Op × Option Reviewer :=
  let ok := b.canAppend f cmd && persisted
  let commit := step b.request b.entries f cmd ok
  (⟨b.request, commit.log, b.history.extend f cmd ok, !ok⟩, commit.send)

theorem header_fixed (b : Broker Op) :
    (b.apply f cmd saved).1.request = b.request := rfl

theorem write_failure_freezes (b : Broker Op) :
    let result := b.apply f cmd false
    result.1.frozen = true ∧ result.1.entries = b.entries ∧ result.2 = none := by
  simp [Broker.apply, failed_append]

theorem frozen_no_send (b : Broker Op) (h : b.frozen = true) :
    (b.apply f cmd saved).2 = none := by
  cases cmd <;> simp [Broker.apply, Broker.canAppend, h, step, decide, Event.send]
  split <;> simp_all
  cases stage b.entries <;> simp

theorem broker_audit (b : Broker Op) (sent : (b.apply f cmd saved).2 = some r) :
    b.frozen = false ∧ saved = true ∧ cmd = .dispatch ∧
    current b.request f ∧ f.authorized r.person b.request = true ∧
    recordedApproval b.request b.entries r ∧ intents b.entries = 0 ∧
    (b.apply f cmd saved).1.entries =
      b.entries ++ [⟨f.now, .dispatch, .changed (.intent r)⟩] := by
  have ok : (step b.request b.entries f cmd (b.canAppend f cmd && saved)).send = some r := sent
  obtain ⟨write, hcmd, _, hc, ha⟩ := send_iff.mp ok
  have unfrozen : b.frozen = false := by
    cases h : b.frozen with
    | false => rfl
    | true => rw [frozen_no_send b h] at sent; contradiction
  exact ⟨unfrozen, (Bool.and_eq_true _ _).mp write |>.2, hcmd, hc, ha, send_audited b.history ok⟩

/-- A denial, revocation, closure or confirmed outcome is final. -/
def Phase.final : Phase → Bool
  | .denied _ | .revoked _ | .closed _ | .finished _ => true
  | _ => false

theorem final_stays_final (h : (stage log).final = true) :
    stage (step q log f cmd saved).log = stage log ∧ (step q log f cmd saved).send = none := by
  cases saved with
  | false => exact ⟨rfl, rfl⟩
  | true =>
    simp only [step, ite_true, stage_append]
    generalize stage log = phase at *
    cases phase <;> simp [Phase.final] at h <;> cases cmd <;>
      simp [decide, whileOpen, Event.next, Event.send] <;>
      grind [Event.next, Event.send]

theorem unknown_reconciled (h : stage log = .unknown) (out : Outcome) :
    stage (step q log f cmd saved).log = .finished out ↔
      saved = true ∧ cmd = .observe q out := by
  cases saved <;> cases cmd <;>
    simp [step, h, decide, whileOpen, Event.next] <;> grind [Event.next]

/-- Revocation by a current human reviewer consumes no credential.
    Once committed, final_stays_final prevents any later dispatch. -/
theorem revoke_approved {person : Reviewer} (hp : stage log = .approved r)
    (hc : current q f) (ha : f.authorized r.person q = true)
    (hd : f.panel = some ⟨person, q, .revoke, f.now⟩)
    (hv : f.authorized person.person q = true) :
    stage (step q log f .review true).log = .revoked person ∧
    (step q log f .review true).send = none := by
  simp [step, decide, hp, whileOpen, ha, fresh_iff.mpr hc, hd, review, hv, Event.next, Event.send]

theorem recovery_closes_approval (h : stage log = .approved r) :
    stage (step q log f .interrupted true).log = .closed .interrupted ∧
    (step q log f .interrupted true).send = none := by
  simp [step, h, decide, Event.next, Event.send]

end Dauda.Approval
