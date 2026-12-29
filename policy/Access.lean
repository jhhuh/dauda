import Std

/-!
Fixed launch permissions. A request comes from the launcher (CLI or TUI)
or a validated user preset. Path checks, environment names and Linux
enforcement are handled separately. Only the CLI can require host state.
-/
namespace Dauda

structure AccessFlags where
  «private» : Bool
  noNet : Bool
  nix : Bool
  ssh : Bool
  display : Bool
  audio : Bool
  deriving DecidableEq, Repr

structure LocalGrants where
  git : Bool
  gh : Bool
  ghConfig : Bool
  gpu : Bool
  deriving DecidableEq, Repr

structure AccessRequest where
  flags : AccessFlags
  localGrants : LocalGrants
  deriving DecidableEq, Repr

def AccessFlags.merge (a b : AccessFlags) (forced : Bool) : AccessFlags :=
  { «private» := a.private || b.private
    noNet := a.noNet || b.noNet || forced
    nix := a.nix || b.nix
    ssh := a.ssh || b.ssh
    display := a.display || b.display
    audio := a.audio || b.audio }

def LocalGrants.merge (a b : LocalGrants) : LocalGrants :=
  { git := a.git || b.git
    gh := a.gh || b.gh
    ghConfig := a.ghConfig || b.ghConfig
    gpu := a.gpu || b.gpu }

def AccessFlags.conflict (r : AccessFlags) (host : Bool) : Bool :=
  (r.private && host) || (r.noNet && (r.nix || r.ssh || r.display || r.audio))

/-- Reject incompatible requests as a whole. Never silently drop a grant. -/
def plan (a b : AccessRequest) (forced host : Bool) : Option AccessRequest :=
  let flags := a.flags.merge b.flags forced
  if flags.conflict host then none else some ⟨flags, a.localGrants.merge b.localGrants⟩

inductive Grant where
  | nix | ssh | display | audio | git | gh | ghConfig | gpu

def AccessRequest.has (r : AccessRequest) : Grant → Bool
  | .nix => r.flags.nix
  | .ssh => r.flags.ssh
  | .display => r.flags.display
  | .audio => r.flags.audio
  | .git => r.localGrants.git
  | .gh => r.localGrants.gh
  | .ghConfig => r.localGrants.ghConfig
  | .gpu => r.localGrants.gpu

variable {a b r : AccessRequest} {forced host : Bool}

theorem approved_iff : plan a b forced host = some r ↔
    r.flags = a.flags.merge b.flags forced ∧
    r.localGrants = a.localGrants.merge b.localGrants ∧
    (r.flags.private = true → host = false) ∧
    (r.flags.noNet = true → r.flags.nix = false ∧ r.flags.ssh = false ∧
      r.flags.display = false ∧ r.flags.audio = false) := by
  cases r
  unfold plan
  dsimp only
  split <;> simp_all [AccessFlags.conflict, and_assoc] <;> grind

/-- Any accepted plan has exactly the requested named grants. -/
theorem grants_exact (ok : plan a b forced host = some r) (g : Grant) :
    r.has g = true ↔ a.has g = true ∨ b.has g = true := by
  obtain ⟨hf, hl, _⟩ := approved_iff.mp ok
  cases g <;> simp [AccessRequest.has, hf, hl, AccessFlags.merge, LocalGrants.merge]

theorem private_stays_private (ok : plan a b forced host = some r)
    (p : a.flags.private = true ∨ b.flags.private = true) :
    r.flags.private = true ∧ host = false := by
  obtain ⟨hf, _, h, _⟩ := approved_iff.mp ok
  have privateState : r.flags.private = true := by simpa [hf, AccessFlags.merge] using p
  exact ⟨privateState, h privateState⟩

theorem offline_stays_offline (ok : plan a b forced host = some r)
    (p : a.flags.noNet = true ∨ b.flags.noNet = true ∨ forced = true) :
    r.flags.noNet = true ∧ r.flags.nix = false ∧ r.flags.ssh = false ∧
    r.flags.display = false ∧ r.flags.audio = false := by
  obtain ⟨hf, _, _, h⟩ := approved_iff.mp ok
  have isolated : r.flags.noNet = true := by simpa [hf, AccessFlags.merge, or_assoc] using p
  exact ⟨isolated, h isolated⟩

def emptyRequest : AccessRequest :=
  ⟨⟨false, false, false, false, false, false⟩, ⟨false, false, false, false⟩⟩

/-- Early rejection by the CLI, preset application and the last check before
    launch give the same decision and grants as a single combined check. -/
theorem staged_exact (a b : AccessRequest) (forced host : Bool) :
    (do
      let parsed ← plan a emptyRequest forced host
      let merged ← plan parsed b forced host
      plan merged emptyRequest forced host) = plan a b forced host := by
  cases forced <;>
    simp only [plan, emptyRequest, AccessFlags.merge, AccessFlags.conflict, LocalGrants.merge,
      Bool.or_false, Bool.or_true] <;>
    split <;> simp_all <;> grind

/-- The two reference tables can be combined for every pair of requests. -/
def flagsPlan (a b : AccessFlags) (forced host : Bool) : Option AccessFlags :=
  let f := a.merge b forced
  if f.conflict host then none else some f

theorem tables_exact (a b : AccessRequest) (forced host : Bool) :
    plan a b forced host =
      (flagsPlan a.flags b.flags forced host).map
        (fun f => ⟨f, a.localGrants.merge b.localGrants⟩) := by
  unfold plan flagsPlan
  dsimp only
  split <;> rfl

end Dauda
