# docs/120 — Declared `lmut` threading and multi-place assignment

Status: §1 (multi-place `<-`), §2 (declared threading, erased), §3 (rebind call sites + must-use) LANDED in stage0. §4: stage1 already parses all three forms (named tuple types, lmut prefix, rebind — no new work needed). §5 dogfood DONE — verdict below.

## §5 dogfood verdict (stage1 parser, cf293e9)

Converted: `decl()` (value+thread form; 1 call site) and `parse_decl_unit()` (void
form; 5 call sites incl. recursion). Both read well — the rebind line at the
boundary is a genuine manifest, and `return parser` at each early exit makes the
thread-back points visible.

Evaluated and REJECTED: `stmt()` — its 7 call sites live in EXPRESSION position
(`if parser.stmt() is s:`, `elif … is`, two bare discards). The rebind form forces
condition restructuring and unused bindings there. Rule of thumb for the style
guide: **declare threading for statement-position boundaries whose results are
bound; keep expression-position helpers silent-lmut.** Also: the postfix
`return if COND` guard cannot thread (its desugared return is bare) — a declaring
function spells such exits as explicit `if COND: return <thread>`.

Dogfood also hardened §2 itself: returns nested in match-EXPRESSION arms carry the
obligation (generic walk, lambdas excluded), and multi-pattern arms share a body so
the rewrite is once-per-node (9f2c7311).

## §6 — Thread slots: the manifest as dataflow (LANDED)

The user-driven extension of §1: block-level mutation manifests without capture
headers. In a multi-place `<-`, a slot naming its own target — the bare binding, or
a (chained) mutating call on it — is a THREAD SLOT:

	parser, out <-
	    if d_opt is d:
	        parser, out.push(d)
	    else:
	        parser.advance(), out

A mutating call "yields" its receiver notationally (the §2 erased-return model
extended from function returns to expression slots): the effect executes in place,
the slot erases, no assignment is emitted — zero overhead with value-semantics
reading. The target list is the mutation manifest; the branches are dataflow.
Slots whose root is not their target stay VALUE slots with §1 simultaneous
semantics, and both kinds mix freely (`p, count <- p.advance(), count + 1`).

Rules:
- **Arm consistency**: every branch must classify slot i the same way. The bare
  target binding is NEUTRAL (thread-erase ≡ self-assign no-op) and matches either.
- **No cross-reads**: a value slot may not be rooted at a binding a thread slot of
  the same assignment mutates — bind it before the `<-`.
- **All-thread form**: when every slot threads, nothing remains to bind and the
  construct desugars to a plain statement-if (E4 does not apply at all).
- **Mixed form**: thread effects hoist into the branch blocks as statements; the
  thread targets join those blocks' `Captures`, making "the target list is the
  capture header" literal (E10 still validates each is a mutable binding).

Implementation: parser/thread_slots.go (classification, cross-read guard, the
statement-form and mixed-form desugars), hooked from both multi-place entry points
(the all-bare-ident tuple-reassign path and the place-list path). Goldens:
src/thread_slots_runtime_test.go. Dogfooded: stage1's parse_decl_unit runs the
flagship form in production parsing (self-resolve 0, 28/28 smokes).

## §7 — The linear model: mutation IS reassignment (DESIGN)

The unifying principle behind §1–§6, stated directly: an `lmut` value has **affine
value semantics at the source level and in-place mutation at the machine level.**

- Source level: the value threads through the code as a chain of reassignments —
  every mutation names the value on the left of a `<-`, so its whole transformation
  history is readable in the text. `parser <- … <- …`.
- Machine level: because the value is linear (one live binding, each reassignment
  targeting the same place), the compiler erases the "move" and mutates in place.
  Zero copies, proven byte-identical IR.

The bridging invariant: **nothing is mutated without being reassigned.** The only
ways to mutate an `lmut` value are `x.field <- v` (direct place write), or a call
that names it: `x <- x.method(…)` / `t, b <- f(…, t, …, b, …)` (§8). A bare
`x.method()` / `f(x)` that mutates `x` without reassigning it is the "silent
mutation" the design eliminates.

Earlier drafts (a §6 heuristic "flag mutations buried in asymmetric conditionals")
were abandoned: measured across the stage1 frontend they over-fired on legitimate
sequential multi-param code (974 → 322 → 60 sites, still mostly legitimate), because
"a conditional mutates two params" is normal imperative code, not a separable
antipattern. The linear model replaces the heuristic with a uniform rule — a
mutation is a reassignment or it is an error — which needs no conditional analysis.

## §8 — The arg-manifest form (LANDED)

The spelling that makes a mutating call a reassignment:

    x <- x.push(v)                       # single target
    table, bound <- walk(value, table, bound)   # multi target

A `<-` (reassign, not declare) whose RHS is a **void** call, where every target is a
mutable binding passed to the call (as an argument or the receiver). The `<-`
targets are a self-documenting manifest of what the call mutates — replacing a
"# mutates table, bound" comment — and the statement **erases** to just the call
(its references do the in-place mutation), so it is zero-overhead: proven to emit
byte-identical IR to the bare call.

Stage0 also recognizes a propagating `try` around a fallible void call.
For example, `draft <- try append(draft, entry)` updates the draft in place
and propagates any error to the caller. Mutations made before the error
remain visible. The same rule applies to field paths and multiple targets.
A fallback or recovery arm may provide a separate value and keeps its
ordinary assignment semantics.

Recognized in the semantic pass (analyzer_value_block_e4.go `isLmutArgManifest` /
`namesAreMutableArgRoots`): the void-return check disambiguates a manifest
(`bound <- bound.push(v)`) from an ordinary value-reassign
(`variants <- parser.enum_variant_block()`), and from a real tuple destructure
(`a, b <- swap(a, b)`). The recognized statement is marked `ArgManifest` on the
TupleBindStmt / AssignStmt; codegen and the interpreter emit only the call.
Goldens: src/lmut_arg_manifest_runtime_test.go.

Next: §9 — the uniform enforcement (a bare `lmut`-mutating call/pass is an error
steering to the §8 reassignment), landed together with the frontend conversion so
the tree stays green.

## §9 — Loop-expression threading (LANDED — composes from existing machinery)

A loop is itself a link in the linear dataflow chain. A `while cond |p, …|:` capture
header (docs/119 §6, already implemented) threads the outer `lmut` bindings through
the loop: each iteration's §8 arg-manifest reassignment mutates them in place, and the
header writes the final state back to the outer binding.

    def skip_ws(p: lmut Parser) -> void:
        while p.more() |p|:
            p <- p.advance()          # §8 arg-manifest, licensed by the |p| capture

    def collect(p: lmut Parser, items: lmut List) -> void:
        while p.more() |p, items|:
            p <- p.advance()
            items <- items.push(p.pos)

    # caller manifests the whole call (§8):
    p <- skip_ws(p)
    p, items <- collect(p, items)

No new machinery: the loop capture header (docs/119 §6) + the §8 arg-manifest
reassignment + the §8 caller manifest compose to give full loop-level threading, all
in-place and zero-overhead. Verified running: src/lmut_loop_thread_runtime_test.go.

Spelling notes vs the original sketch (`while cond |p| -> p:` returning `p`):
- Elisa function bodies require an explicit `return` (no bare trailing-expression
  return — `def f() -> i64: 5` is an error), and the loop-expression *value* form binds
  via `x =` NEWLINE INDENT `loop` (docs/119 §3), not an inline `= while …` / `return
  while …`. So the value/return-threading variant is spelled with the block-RHS binding.
- The simplest form (used above) is a **void** function that threads in place via the
  capture; the caller manifests with `p <- f(p)`. This avoids a declared-threading
  return entirely and is the recommended shape.
- Remaining polish (not blocking): claiming a declared-threading call inside a loop body
  (`item, p <- p.next()`) still needs the `rebind` spelling (§3), and the inline
  `= while`/`return while` sugar is unimplemented (the block-RHS form is the spelling).

## §10 — Return-position value-if threading (LANDED)

The §7 linear model wants branches to be pure values and mutation to land on exactly
one visible `<-`. For a declared-threading function whose result depends on a condition,
the flat fall-through

    def read_op(lexer: lmut Lexer, m: bool) -> (tok: Token, lexer: lmut Lexer):
        if m:
            return make_token(1), lexer
        rebind rest, lexer = lexer.read_rest()
        return rest, lexer

reads better as an explicit-branch value-`if` whose value is returned:

    def read_op(lexer: lmut Lexer, m: bool) -> (tok: Token, lexer: lmut Lexer):
        return if m:
            make_token(1), lexer
        else:
            rebind rest, lexer = lexer.read_rest()   # branch carries a claim…
            rest, lexer                              # …then yields the thread tuple

What this required (the gap the earlier dogfood hit):
1. **Parser** — `return if cond:` was being swallowed by the bare postfix guard
   `return if cond` (docs/postfix-guard). Disambiguated by lookahead: a `:` at bracket
   depth 0 before the newline is the value-if block; a newline is the guard
   (`returnIfIsValueForm`). The value-if branches parse in expression-block context so a
   branch tail may be a bare `a, b` tuple (docs/119 §2).
2. **Declared-threading erasure** (§2) — the return value is now a `TernaryExpr` (or
   `ExprBlock`/`MatchExpr`) wrapping the tuple leaves, not a flat literal tuple. The
   erasure recurses through the value-expression shape and erases the threaded slots at
   each yielding leaf (`rewriteReturnValue`).
3. **E4 + §10 exemptions** — a branch's `rebind …, lexer = lexer.read_rest()` mutates the
   outer `lexer` through a call *inside a value block*. That call carries the §3 rebind
   claim, so it is the sanctioned thread, not a hidden write: `callThreadsName` exempts
   §6 thread-slot effects and §3 claimed calls from both the E4 mutating-call rule and
   the §10 uniform rule.

Zero-overhead is preserved: both branches lower to in-place mutation on the same
`mutable Lexer&`; the tuple notation erases. Verified running on the native backend:
src/return_value_if_thread_runtime_test.go (true arm and the nested-rebind else arm both
thread every in-place mutation back to the caller).

Form status (the three return shapes considered):
- **Form 1** (explicit `else`, `return` per branch): works, simplest.
- **Form 2** (`return if …`, THIS section): now works, including a branch that carries a
  `rebind` claim before its tail tuple.
- **Form 3** (ML/Rust bare trailing-expression return, no `return` keyword): still needs
  a general "function trailing-expression return" language feature (`def f() -> i64: 5`
  is an error) — deferred as its own proposal, since it changes every function.

Known limitation: the tree-walking **interpreter** copies the struct in the
ExprBlock/rebind branch path, so `-emit interpret` under-threads the nested-rebind arm.
The native/LLVM backend (the shipping target) is correct; the interpreter divergence is a
pre-existing value-block limitation, tracked separately.

## §11 — Implicit threading: every lmut param is a compile-time return slot (LANDED)

The uniform model (user, 2026-07-06): an `lmut` parameter implicitly appends itself to
the function's compile-time return type — no §2 notation needed. `def read_type_suffix
(lexer: lmut Lexer) -> sview?` has implicit type `-> (lexer: lmut Lexer, sview?)`;
a void lmut mutator's implicit type is just its threaded receivers. All of it is
NOTATION — codegen is unchanged (in-place mutable refs, real return only). The tuple
exists so the dataflow typechecks and can be tracked root-to-leaf.

Call-site spellings (both landed):

    lexer <- lexer.advance_char()                 # void: §8 manifest (unchanged)
    lexer, suffix <- lexer.read_type_suffix()     # arrow claim: lexer threads, suffix binds
    rebind suffix: sview?, lexer = lexer.read_type_suffix()   # rebind claim (fresh binding)

- Claims are now valid against ANY lmut argument (checkLmutThreadClaims implicit-slot
  pass; astParamIsLmut) — §2 declaration no longer required. §2 notation remains legal
  but is redundant; must-use stays ungated only for explicitly-declared functions
  (the §10 gate covers the rest).
- The arrow spelling: tryParseTupleBindStmt's `<-` path extracts targets naming an
  arg/receiver root of a single-call RHS as claims (mirrors parseRebindStmt); the
  remaining target(s) bind the real return (1 → plain AssignStmt, n → TupleBindStmt).
  Convention note: naming your own binding as a target of a call-RHS `<-` IS a thread
  claim (same convention as rebind and §6 slots) — a claim on a non-lmut arg errors.

## §12 — Single-place thread assignment: the total value-if (LANDED)

The strict conditional form: mutation of an lmut value under a conditional is a TOTAL
value-if — every branch either threads the value in place or yields it unchanged:

    lexer <-
        if width > 1:
            lexer.advance_chars(width)   # thread: effect in place, yields lexer
        elif width == 1:
            lexer.advance_char()
        else:
            lexer                        # neutral: yields lexer unchanged (no-op)

§6 thread slots extended from multi-place tuples to the single-target form
(parser desugarSingleThreadAssign in thread_slots.go): every leaf of a branchy RHS
(TernaryExpr / ExprBlock) is classified against the target — a mutating call rooted at
it THREADS (implicitly yielding its receiver, §11), the bare binding is NEUTRAL, and
anything else is a VALUE. All-thread/neutral ⇒ erases to a plain statement-if over the
in-place mutations (zero overhead; `else: lexer` compiles to nothing). Thread+value
mixed ⇒ arm-consistency error. No thread leaves ⇒ untouched §1 value assignment
(`total <- if c: total + 5 else: total` still works). A bare call RHS is NOT
intercepted (stays the §8 manifest, whose semantic void-check disambiguates).

E7 (value-if requires else) gives the totality for free: the no-op path must be
written `else: lexer`, making "this path leaves lexer unchanged" visible.

The §8 argument form also works when every branch ends in a free function
returning void. Each call must take the same binding through a mutable
parameter. The parameter may occur at any position.

    table <-
        if has_destination:
            check_destination(body, table)
        else:
            check_expression(body, table)

Only the final call in each branch can claim the assignment. Mutating an
unrelated outer binding still requires its own explicit threading.

Goldens: src/single_thread_assign_runtime_test.go (all arms, native),
src/implicit_thread_claims_runtime_test.go (both claim spellings, native).
Known: the tree-walking interpreter under-threads these forms (pre-existing
value-block copy limitation); the LLVM backend is correct and authoritative.
