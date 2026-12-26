package ast

import "elisacore/src/lexer"

type Stmt interface {
	Node
	stmtTag()
}
type AssignStmt struct {
	Position lexer.Pos
	Target   Expr
	Value    Expr
	Optional bool
	// FastMath marks an assignment whose value expression should be emitted under full fast-math
	// FP (reassociation etc.), regardless of the enclosing function's setting. Set on the
	// accumulator update of every comprehension fold: a fold's reduction order is defined as a
	// vectorizable tree reduction, not strict left-to-right, so its FP accumulator reassociates by
	// default (no `by simd` marker needed; integer accumulators are unaffected) (docs/79 Part IV).
	FastMath bool
	// AsOverlayCall is set by the analyzer when the assignment TARGET is a guest-overlay write
	// accessor — `base.field[mem] = value` over a `GuestVAddr[L]` carrier (docs/107). It carries the
	// equivalent `MemoryManager_WriteU<N>(mem, base + offset, value)` CallExpr; when set, the backend
	// emits that call and ignores Target/Value, so the write lowers byte-identically to the
	// hand-written store. Mirrors IndexExpr.AsOverlayCall for the read form.
	AsOverlayCall *CallExpr
	// ArgManifest marks a docs/120 §8 arg-manifest `x <- x.method(…)`: the RHS is a void
	// call that mutates x in place (x is its receiver/argument), so there is nothing to
	// assign — the target is a manifest of what the call mutates. Set by the semantic pass;
	// codegen/interpret emit only Value (the call).
	ArgManifest bool
	// WriteThrough marks `x <- v` on a MUTABLE scalar-reference binding (`x: mutable i64& = &v`)
	// whose RHS is a scalar: it stores THROUGH the reference, and x keeps its referent. Set by
	// the semantic pass (a reference RHS rebinds the slot instead). Codegen used to take the
	// slot as the destination and coerce the scalar to a pointer: `x <- 5` rebound x to
	// address 5, and the next read through x crashed.
	WriteThrough bool
}
type AugAssignStmt struct {
	// CollectionAppend is the checked push or bulk extend lowering for darray +=.
	CollectionAppend *CallExpr
	Position         lexer.Pos
	Op               lexer.TokenKind
	Target           Expr
	Value            Expr
}
type AsRefAssignStmt struct {
	Position lexer.Pos
	Target   Expr
	AsKind   string
	Value    Expr
}
type VarDeclStmt struct {
	Position lexer.Pos
	Name     string
	Mutable  bool
	// BindingExplicit distinguishes `mutable name: T` / `const name: T` from the
	// legacy `name: mutable T` spelling. In the explicit form the prefix controls
	// whether the local slot can be rebound, while `mutable` inside T controls
	// write-through capability of a reference value.
	BindingExplicit bool
	Type            TypeExpr
	Value           Expr
	Owner           Expr
	// Ghost marks a verification-only local (`ghost x: T = expr`). It exists solely to give the
	// prover a value to reason about (usable in requires/ensure/invariant/assert) and is fully
	// ERASED from codegen. SOUNDNESS: no real variable/return/field/effect may depend on a ghost
	// value (enforced in the analyzer), and the backend emits nothing for a ghost decl.
	Ghost bool
	// Binder marks a local the parser declares for a name a pattern binds, such as a machine
	// arm's payload alias or input binder. The source never wrote `name = value`, so the local
	// is not the untyped redeclaration that the silent-shadow diagnostic looks for.
	Binder bool
}
type LetDestructureStmt struct {
	Position lexer.Pos
	Pattern  *MoveBindStructPattern
	Value    Expr
}
type TupleBindName struct {
	Position lexer.Pos
	Name     string
}
type TupleBindStmt struct {
	Position lexer.Pos
	Names    []TupleBindName
	Declare  bool
	Value    Expr
	// Threaded holds the checked scalar assignment, discard or bare call
	// left after removing resolved in-place parameters from a mixed binding.
	Threaded Stmt
	// ArgManifest marks a docs/120 §8 arg-manifest `t1, … <- call(…)`: the RHS is a void
	// call that mutates the named mutable bindings in place (they are its arguments), so
	// there is nothing to destructure — the names manifest what the call mutates. Set by the
	// semantic pass; codegen/interpret emit only Value (the call).
	ArgManifest bool
}
type MoveBindStmt struct {
	Position lexer.Pos
	Value    Expr
	Store    Expr
	Pattern  MoveBindPattern
}
type DeferMode int

const (
	DeferModeBlock DeferMode = iota
	DeferModeFunction
)

type DeferStmt struct {
	Position lexer.Pos
	Mode     DeferMode
	Body     []Stmt
}
type ReturnStmt struct {
	Position lexer.Pos
	Value    Expr
}
type BreakStmt struct {
	Position lexer.Pos
}

// MachineCoverageStmt is a compile-time-only obligation emitted by the `machine over`
// desugar (docs/125 §9.1): it carries, per state, the input-domain coverage the analyzer
// must verify once the input's TYPE is known. It has NO runtime effect (the real dispatch
// is the desugared if-ladder); the analyzer resolves `Input`'s type and enforces:
//   - closed const-enum input → every state must spell all variants as explicit tags; an
//     unguarded `_` is REJECTED (a wildcard erases the add-a-variant safety net), and a
//     missing tag is a hard error naming it;
//   - open input (char/int) → every state must end in the unguarded wildcard `_` (the
//     Tier-1 totality rule, moved here from the parser so both tiers share one check).
type MachineCoverageStmt struct {
	Position lexer.Pos
	Input    Expr // the machine's input expression; its resolved type selects the tier
	States   []MachineCoverageState
}

// MachineCoverageState is one state's input coverage: the enum-member names it handles via
// unguarded, payload-unconditional tag arms, and whether it has such an unguarded wildcard.
type MachineCoverageState struct {
	Position    lexer.Pos
	Name        string
	Tags        []string // enum-member names covered by unguarded tag arms
	HasWildcard bool     // an unguarded, payload-unconditional `_` arm is present
}
type ContinueStmt struct {
	Position lexer.Pos
}
type IfStmt struct {
	Position lexer.Pos
	Hint     BranchHint
	Cond     Expr
	Then     []Stmt
	Elifs    []ElifClause
	Else     []Stmt
	// FromSource marks an IfStmt the programmer WROTE as a block `if:` statement — set
	// only at the source-if lowering site (lowerIfClauses' plain-condition path). Every
	// synthetic IfStmt (postfix-guard desugar, loop-header wrapper, machine lowering,
	// comprehension filters, …) leaves it false, so the strict-flow block-`if` ban
	// (docs/125 §6b) is zero-FP by construction: it can only fire on written syntax.
	FromSource bool
}
type WhileStmt struct {
	Position lexer.Pos
	Hint     BranchHint
	Cond     Expr
	Body     []Stmt
	// Captures are the loop-header capture names (`while cond |parser|:`, docs/119 §6):
	// the loop's declared mutation manifest. Notation only — no codegen effect; the
	// §10 linear-mutation checker licenses mutating calls on captured bindings.
	Captures []string
	// RuntimeProgressBackstop marks a synthesized loop whose `decreases` measure is a
	// runtime-backstopped CLAIM, not a proof obligation (docs/125 §5: a `machine from`
	// cycle's measure). The measure is still type-checked, and proved when the body is
	// straight-line, but an unprovable measure is recorded ProofRuntime SILENTLY — no
	// advisory lint, no -strict escalation — because the machine's runtime progress check
	// (and `can Unsafe.AssumeProgress`) is the intended mechanism. Only the desugarer sets it.
	RuntimeProgressBackstop bool
}
type ForStmt struct {
	Position lexer.Pos
	Reverse  bool
	Name     string
	Start    Expr
	End      Expr
	Step     Expr
	Op       lexer.TokenKind
	Body     []Stmt
	// PreReserve is a compiler-synthesized `ys.reserve(bound)` emitted before the loop when
	// analysis proves a bounded darray fill.
	PreReserve  Stmt
	PreReserves []Stmt
	// AutovecExpected marks a compiler-synthesized fused loop (an indexed-store comprehension
	// build) whose shape was deliberately lowered to be vectorizer-legal and whose body is
	// call-free — so if it fails to auto-vectorize at -O2/-O3 that is a real efficiency
	// regression worth a -Wperf warning (docs/79 Part IV). Set by the comprehension desugars; the
	// backend tags the loop's latch with `!llvm.loop` metadata carrying the marker + source
	// position, then a post-optimization pass warns for any marked loop left un-vectorized.
	AutovecExpected bool
	// AutovecReason is a short human label for the construct that produced this loop ("comprehension
	// map", "fold reduction"), embedded in the marker so a -Wperf warning can name what failed to
	// vectorize rather than describing it generically. Only meaningful when AutovecExpected is set.
	AutovecReason string
}

// HalfOpenRangeLoop gives the operator and end a ForStmt uses for a range written with `op`
// and `end`. An inclusive range, `lo ..= hi` (or a bare `..` recovered as inclusive), counts
// upward only and becomes `lo ..< (hi + 1)`. The sum and its literal both take position `pos`,
// which no written `hi + 1` can share, so the backend can still compare against `hi` itself
// and stop after the type's maximum. Every other operator is returned unchanged.
func HalfOpenRangeLoop(op lexer.TokenKind, end Expr, pos lexer.Pos) (lexer.TokenKind, Expr) {
	if op != lexer.TOKEN_RANGE && op != lexer.TOKEN_RANGE_LE {
		return op, end
	}
	return lexer.TOKEN_RANGE_LT, &BinaryExpr{Position: pos, Op: lexer.TOKEN_PLUS, Left: end, Right: &IntLit{Position: pos, Value: "1"}}
}

type IterBindMode int

const (
	IterBindValue IterBindMode = iota
	IterBindRef
	IterBindMutableRef
)

type IterForStmt struct {
	ProtocolLoop         []Stmt // Checked cursor expansion, including lexical cleanup.
	Position             lexer.Pos
	Reverse              bool
	Pattern              MoveBindPattern
	Mode                 IterBindMode
	Source               Expr
	PatternFilter        MatchPattern
	PatternFilterSubject string
	WhereFilter          Expr
	Filter               Expr
	Body                 []Stmt
	// PreReserve is a compiler-synthesized `ys.reserve(src.count)` emitted before the loop when
	// auto-reservation infers a bounded fill over this iterable (region inference, Phase A). Set
	// by the analyzer, emitted by codegen; nil when the loop is not an eligible fill.
	PreReserve  Stmt
	PreReserves []Stmt
	// MovedSource marks a consuming move-drain: `for x in move c:`. Each element is moved OUT of
	// the owned container `c` (binds by value, like IterBindValue — codegen is identical), the
	// loop body must consume each moved element, and the container's must-consume obligation is
	// discharged after the loop. This is the ONLY sanctioned way to drain a container of affine
	// (must-consume) handles; non-consuming removal (clear/truncate/remove) is rejected for such
	// element types. Mode stays IterBindValue so backend value-binding lowering is reused verbatim.
	MovedSource bool
}
type ParallelForStmt struct {
	Position  lexer.Pos
	Name      string
	IndexName string
	Source    Expr
	Body      []Stmt
}
type MatchStmt struct {
	Position lexer.Pos
	Value    Expr
	Store    Expr
	Arms     []MatchArm
}
type ExpectPatternStmt struct {
	Position lexer.Pos
	Value    Expr
	Patterns []MatchPattern
}
type InStoreStmt struct {
	Position lexer.Pos
	Store    Expr
	Body     []Stmt
}
type CanStmt struct {
	Position                    lexer.Pos
	Permissions                 []PermissionRef
	Body                        []Stmt
	SuppressPermissionInference bool
	As                          string // checked `as <Family>` re-attribution target (Phase 4); "" if absent
	// HandlerName/HandlerArgs are populated by `can Effect with Handler(args):`.
	// The handler is selected statically; no runtime handler object is created.
	HandlerName string
	HandlerArgs []Expr
}
type ScopeStmt struct {
	Position lexer.Pos
	Guard    Expr
	Body     []Stmt
}
type PoolStmt struct {
	Position lexer.Pos
	Name     string
	Workers  Expr
	Body     []Stmt
	// Nursery identifies parser-generated structured-concurrency scopes. Borrowed
	// nurseries bind a compiler-generated Name alias to BorrowedPool and must not
	// create or shut down that existing pool.
	Nursery      bool
	BorrowedPool string
	// DefaultWorkers distinguishes `nursery:` from an explicit worker count.
	DefaultWorkers bool
}
type LockStmt struct {
	Position  lexer.Pos
	Mutex     Expr
	GuardName string
	Body      []Stmt
}
type MatchArm struct {
	Position lexer.Pos
	Pattern  MatchPattern
	Body     []Stmt
	// Guard is the optional arm-header guard (docs/122 §5.1: `Pattern if cond:`).
	// Pattern bindings are in scope; a guarded arm never discharges exhaustiveness.
	// Fanned-out `A | B:` alternatives share the same Guard expr (like Body).
	Guard Expr
}
type PassStmt struct {
	Position lexer.Pos
}
type SignalStmt struct {
	Position    lexer.Pos
	Permissions []PermissionRef
}
type PanicStmt struct {
	Position lexer.Pos
	Message  Expr
}
type ExprStmt struct {
	Position lexer.Pos
	Expr     Expr
	// AnalysisOnly marks a compiler-synthesized pre-reserve kept only for semantic analysis (view
	// invalidation and growth facts). Codegen must not emit it: the buffer is not provably private,
	// and an eager reserve there writes into storage another header still aliases.
	AnalysisOnly bool
}
type StaticIfStmt struct {
	Position lexer.Pos
	Cond     Expr
	Then     []Stmt
	Elifs    []StaticElifClause
	Else     []Stmt
}

// Branches lists the bodies of all branches, whichever of them the condition selects.
func (s *StaticIfStmt) Branches() [][]Stmt {
	branches := [][]Stmt{s.Then}
	for _, elif := range s.Elifs {
		branches = append(branches, elif.Body)
	}
	return append(branches, s.Else)
}

type StaticErrorStmt struct {
	Position lexer.Pos
	Message  Expr
}
type StaticAssertStmt struct {
	Position lexer.Pos
	Cond     Expr
	Message  Expr
}

// AssertByStmt is a Dafny-style proof-carrying assert: `assert COND by:` followed by an indented
// proof block. The block holds verification-only statements (lemma calls, nested asserts) that
// establish intermediate facts used ONLY to prove COND. After the assert, ONLY COND is exported as a
// fact (the block's facts are scoped out). The whole proof block is erased from codegen; COND itself
// lowers to an ordinary (debug-gated) assertion check.
type AssertByStmt struct {
	Position lexer.Pos
	Cond     Expr
	Proof    []Stmt
	// Scoped marks a CLOSED-WORLD proof block (docs/99): written `assert COND by scoped:`. The block is
	// discharged using ONLY the facts cited inside it (lemma `use`-calls, nested asserts) — ambient flow
	// and assert facts from the enclosing scope are walled out. This makes the proof STABLE: its verdict
	// depends only on the cited facts, not on unrelated surrounding code that might otherwise perturb the
	// solver's hypothesis set. A non-scoped `by:` block keeps the original open-world behavior.
	Scoped       bool
	ScopedTheory string // optional explicit theory marker: `assert COND by scoped: arithmetic|bitvector`
}

// ProofBlockStmt is a standalone closed-world proof region:
// `proof GOAL:` followed by verification-only statements. The block proves GOAL from facts cited
// inside the block only, exports GOAL as the sole downstream fact, and is erased from codegen.
type ProofBlockStmt struct {
	Position lexer.Pos
	Goal     Expr
	Proof    []Stmt
}

// AssertHoleStmt is the explicit docs/98 proof-hole query: `assert ?`. It asks the analyzer to print
// the in-scope goal/fact report at this position and is erased from execution/codegen.
type AssertHoleStmt struct {
	Position lexer.Pos
}

// ProofUseStmt cites lemmas inside an `assert ... by:` proof block:
// `use LemmaA, LemmaB(args)`. It is verification-only sugar over statement-position lemma calls.
type ProofUseStmt struct {
	Position  lexer.Pos
	Citations []Expr
}

// ContractKind distinguishes value-contract clauses.
type ContractKind int

const (
	ContractRequire       ContractKind = iota // precondition: `requires <bool-expr>` at function start
	ContractEnsure                            // postcondition: `ensure <bool-expr>` (may use `result`/`old(...)`)
	ContractInvariant                         // in-body assertion: `invariant <bool-expr>`, checked in place
	ContractDecreases                         // termination measure: `decreases <int-expr>` (docs/86 brick 86-7)
	ContractDecreasesWild                     // termination opt-out: `decreases * "reason"` (Dafny-style wildcard)
	ContractUses                              // named-contract application: `uses Name(args)` (docs/97)
)

// ContractStmt is a value-contract clause written as a leading body statement. The parser produces
// it for `requires <bool-expr>`; the function-decl parser lifts leading ones into FuncDecl.Requires
// (so it normally never reaches the statement analyzer/backend — see liftLeadingRequires).
type ContractStmt struct {
	Position    lexer.Pos
	Kind        ContractKind
	Cond        Expr
	Proof       []Stmt // non-empty for `requires/ensure COND by scoped:`
	ScopedProof bool
	WildReason  string // non-empty iff Kind == ContractDecreasesWild; the mandatory reason string
	// UsesName / UsesArgs hold a named-contract application `uses Name(args)` (Kind == ContractUses,
	// docs/97). UsesName is the contract's name; UsesArgs are the positional application arguments that
	// bind to the contract's formal parameters. Both empty for every other Kind.
	UsesName     string
	UsesTypeArgs []TypeExpr
	UsesArgs     []Expr
}
type StaticAssertBlockStmt struct {
	Position   lexer.Pos
	Assertions []StaticAssertItem
}
type StaticBlockStmt struct {
	Position lexer.Pos
	Body     []Stmt
}
type DiscardStmt struct {
	Position lexer.Pos
	Value    Expr
}
type RegionStmt struct {
	Position  lexer.Pos
	Name      string
	Capacity  Expr
	OwnerName string
	// Allocator selects the region's backing allocator via `region NAME(cap) using <name>:`.
	// Empty means the compile-time default backend; "malloc" backs blocks with libc malloc.
	Allocator string
	// Lazy marks a compiler-synthesized region (e.g. `in auto:`) whose first block is
	// created on demand by arena_alloc rather than eagerly at the declaration. A region
	// that never allocates costs only a zero-initialized Arena slot and an empty free.
	Lazy bool
	// UserAuto marks a region the USER wrote as `in auto:` (vs the parser's own
	// function/loop auto-wraps, which share the synthesized name but must not
	// warn). Drives the `in auto:` deprecation diagnostic.
	UserAuto bool
	Body     []Stmt
}
type DestroyStmt struct {
	Position lexer.Pos
	Name     string
}

// PromoteStmt is `promote <value> into <region>`: a copy-promote that relocates a
// value's own backing storage into a longer-lived region and re-types its
// provenance to that region. See docs/67.
type PromoteStmt struct {
	Position lexer.Pos
	Value    Expr
	Region   string
}

func (n *PromoteStmt) Pos() lexer.Pos { return n.Position }
func (*PromoteStmt) nodeTag()         {}
func (*PromoteStmt) stmtTag()         {}

// AdoptStmt is `adopt <child-region> into <parent-region>`: splices an entire
// child region into a longer-lived parent, consuming the child. See docs/67.
type AdoptStmt struct {
	Position lexer.Pos
	Child    string
	Parent   string
}

func (n *AdoptStmt) Pos() lexer.Pos { return n.Position }
func (*AdoptStmt) nodeTag()         {}
func (*AdoptStmt) stmtTag()         {}

type LeakStmt struct {
	Position lexer.Pos
	Name     string
}
type MarkStmt struct {
	Position   lexer.Pos
	RegionName string
	Name       string
}
type CheckpointStmt struct {
	Position lexer.Pos
	Name     string
	Target   Expr
	Body     []Stmt
}
type GroupedCheckpointStmt struct {
	Position lexer.Pos
	Targets  []Expr
	Body     []Stmt
}
type RestoreStmt struct {
	Position   lexer.Pos
	RegionName string
	MarkName   string
}
type RestoreCheckpointStmt struct {
	Position lexer.Pos
	Name     string
}
type ResetStmt struct {
	Position lexer.Pos
	Name     string
}
type ElifClause struct {
	Position lexer.Pos
	Hint     BranchHint
	Cond     Expr
	Body     []Stmt
}
type StaticElifClause struct {
	Position lexer.Pos
	Cond     Expr
	Body     []Stmt
}
