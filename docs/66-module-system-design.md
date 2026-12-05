# 66 — Module system design (library composition without name collisions)

## Motivation

Elisa has one flat global declaration namespace. Two files that both declare a
top-level name collide, even when the declarations are identical. Concretely, the
emulator cannot pull in the stdlib `dict` because `collections.elisa → deque.elisa →
arena.elisa` declares `const PROT_READ = 0x1` while the emulator already declares
`const PROT_READ: int = 1` (address_space.elisa) — same value, but a "duplicate
declaration" error. This blocks composing any library that incidentally shares a
common name with the consumer.

The fix is real per-module namespacing so a library's declarations are isolated and
referenced explicitly (qualified or via `using`).

## What already exists (build on this)

- `namespace Name:` / `module Name:` — an **indented block** whose decls are prefixed
  with `Name.` (`ast.NamespaceDecl`, parser `parseNamespaceDecl`).
- `using Name` — brings a namespace's names into scope (`ast.UsingDecl`).
- Resolution: `flattenScopedDeclsWithVisibility` recursively qualifies decls
  (`joinQualifiedName`), threads `using` inheritance and `private` visibility, and
  `visibleNameCandidates` / `withResolutionContext` resolve qualified+`using` names.
  `currentNamespace` / `currentUsings` track context during analysis.

So name *resolution* across namespaces works today. Three things block using it for
library composition:

## The three gaps

### 1. The include model concatenates before parsing (no module boundaries)

`buildProjectLoadedProgram` / `readSourceWithIncludes` textually concatenate every
included file into ONE source buffer, parsed once. After concatenation there are no
file boundaries, so there is nowhere to attach a per-file namespace. A file-level
`module std` "namespace the rest of this file" directive can't work — post-concat it
would namespace everything after it across file seams.

**Design:** make `include` able to wrap an included file's decls in a namespace at the
**AST** level, not textually. Two sub-options:
- (a) **Namespaced include**: `include "path/x.elisa" as std` — the include expander/
  loader parses `x.elisa` (and its transitive includes) as its own unit and wraps the
  resulting decls in a synthetic `NamespaceDecl{Name: "std"}`. Reuses all existing
  namespace resolution. Minimal new surface; the wrapping is the only new mechanic.
- (b) **File-declared module**: a file may start with `module std` (no block) and the
  loader treats the whole file's decls as that module. Requires the loader to track
  per-file decl groups (parse-per-file) rather than concatenate. Cleaner for authors,
  bigger loader change.

Recommended: **(a) first** (smaller, reuses the block-namespace path), **(b)** later as
sugar once parse-per-file exists.

### 2. The runtime contract is 77 hardcoded bare names

The backend/semantic reference ~77 runtime functions by **unqualified** name
(`arena_alloc`, `arena_dict_get`, `arena_da_append`, `ctx_strlen`, …) — codegen emits
calls to these literal symbols, and generic collection ops monomorphize into them. If
the stdlib is namespaced (`std.arena_dict_get`), every one of these breaks.

**Design — reserved runtime namespace / global carve-out:** the runtime-support layer
(arena, ctx_*, the generic collection ops the compiler lowers to) stays in a reserved
global namespace that is *always* in scope and is what codegen targets. Options:
- Keep the runtime files in the global namespace (do NOT namespace them); only
  namespace *other* libraries. The collision class we hit (PROT_READ) is between a
  library and the consumer, not the runtime per se — but `arena.elisa` mixes the
  runtime allocator with OS constants, so it would need splitting: runtime symbols stay
  global, the OS-constant decls move under a namespaced `os` module (or are guarded).
- Or: tag codegen-referenced runtime functions as "extern-C-like" reserved names exempt
  from namespacing, and let everything else namespace normally.

Either way the 77 names must be enumerated and pinned as the stable codegen↔runtime ABI.
This is the bulk of the work and the main risk.

### 3. `static if` and generic monomorphization interaction

`arena.elisa`'s consts are inside `static if ARENA_BACKEND == …:`. Namespacing must
compose with `static if` (the flattener already recurses `StaticIfDecl`). Generic
collection ops instantiated from a namespaced `dict` must still emit the reserved
runtime symbol names (per gap 2), independent of the call site's namespace.

## Migration / staging (opt-in, non-breaking)

1. **Reserved runtime namespace**: enumerate the 77 names; split `arena.elisa` so the
   allocator/runtime stays global and OS constants move to a namespaced/guarded module.
   No consumer changes yet. (Largest, riskiest step — do first, in isolation.)
2. **Namespaced include `… as std`**: implement AST-level wrapping; add a test that two
   files declaring the same name compose when one is included `as`.
3. **Namespace the stdlib** behind `std` (collections/heap/strings/…), runtime symbols
   excepted. Existing global consumers keep working (they don't use the namespaced
   form); new consumers `include … as std` + `using std`.
4. **Emulator**: `include elisacore_std … as std` → `dict` composes (PROT_READ etc. now
   `std.os.PROT_READ`, no clash with the emulator's global `PROT_READ`).
5. (later) File-level `module` sugar via parse-per-file.

## Scope / risk

This is a multi-session, compiler-architecture effort. The high-risk core is gap 2 (the
77-name runtime ABI carve-out) and gap 1 (include-model change from concatenate-then-
parse to parse-and-namespace). Do step 1 in isolation with the full `go test ./src/...`
suite + the emulator boot as the regression gate before touching consumers.

## Not required for the boot-speed work

The symbol-index that motivated this (O(1) export lookup in the loader) does **not**
need the module system: it can use a contained darray-based open-addressing hash inside
module.elisa (no stdlib `dict`, no compiler change). The module system is the strategic
fix for library composition generally; the boot-speed win should not wait on it.

---

# Language smoothing: the agreed model (supersedes the staging above where they conflict)

Goal: remove confusing flexibility — fewer, orthogonal rules. The driving principle is
that several distinct concerns kept getting fused; each gets exactly one mechanism.

## Three orthogonal axes (never fuse them)

1. **Physical / files** — `import "path"` compiles a file's text into the program.
   Dedup'd, cycle-checked (the existing textual include). A file may declare zero, one,
   or many `module` blocks; bare top-level decls go global. **Files are pure packaging.**
   You never "import names from a file."
2. **Elision / qualifier removal** — `using` operates on **logical modules** (which are
   file-independent; a module may span files). `using Geo` brings ALL of Geo's public
   names unqualified (this is the "import *"); `using Geo::{Point, distance}` brings
   SELECTED names. Anything not elided is still reachable as `Geo::name`. Elision ≠ hiding.
   A module alias (`using Geo as G`) is a second name for the same module, so `using`
   through it imports from the module it names: `using G` brings in all of Geo's public
   names and `using G::Point` brings in `Geo::Point`.

   ```elisa
   module Scope:
       using Geo as G
       using G::Point          # the same as `using Geo::Point`
       def origin() -> Point:
           Point{x: 0, y: 0}
   ```
3. **Encapsulation / hiding** — `private`/`public` inside `module` (already enforced
   cross-namespace via `canAccessPrivateName`). The only hiding mechanism, author-side.

Rejected: `from "../file.elisa" import X` (and `include … as file1` then `from file1 …`)
— all re-fuse file=module, force per-file boundaries, and reintroduce the directory-as-
identity pain. Because selection is **module-based**, file-loading never needs file
boundaries, so this whole model ships WITHOUT the parse-per-file rewrite (gap 1 above is
sidestepped for imports; it remains only if file-level `module` sugar is ever wanted).

## Qualified access: `::` vs `.`

- `::` → every namespace/module path, for types AND call callees: `Geo::Point`,
  `Module::func(x)`, `Module::CONST`.
- `.` → only value member access: fields and in-scope UFCS methods (`p.x`, `value.m()`).
- A function from an UNIMPORTED module is callable only qualified-and-free
  (`Module::doThing(x)`), never `value.Module::doThing()`. To get method syntax, import
  it. Deprecate `.` as a qualified-name separator (today both `.`/`::` are accepted).

## Construction: one rule each

- `Type{ field: v, … }` — the default constructor. Always available; named fields; all
  required unless a field has a default; no positional brace form. (Verified semantics.)
- `def Type(…) -> Type` — custom/overloaded constructors (ordinary functions sharing the
  type's name; overload by first-arg). A 1-arg `Type(x)` is just the conversion form (a
  cast is a single-arg constructor: `x.u64()` ≡ `u64(x)`).
- `__init__` and `@init` are REMOVED (consolidated to the above). In-place initializers
  (`self: mutable T&`) are a separate future feature, if ever needed — not `__init__`.

## UFCS / calls

- Uniform call syntax: a free `def f(self: T&, …)` is callable as both `f(x)` and `x.f()`.
- `x.Name()` ≡ `Name(x)` (type ⇒ constructor/cast, else function). DONE.
- Free-call overload resolution by first-arg type. DONE.
- Primitive receivers, incl. bare integer literals (`7.inc()`). DONE.
- Dot-notation should accept explicit type args (`value.m[T](…)`). PLANNED.
- `@method` to be REMOVED (every in-scope function is dot-callable; nothing should force
  dot-only). **BLOCKED**: the stdlib (collections/names/heap/builders) relies on `@method`
  to keep short method names (`builder`, `push`, `finish`, `value`, …) out of global scope
  so they don't collide with the same words used as parameters. Removing `@method` must
  therefore wait until those methods live in `module` blocks (then accessed via `using`).
  Ordering: modularize the stdlib first, then drop `@method`.

## Implementation status (this effort)

DONE (compiler):
- `x.Name()` cast/UFCS unification; free-call overload resolution; string-literal `cstr`
  receivers; selective import `from Module import name` (will be re-spelled `using
  Module::{…}` per the model above); removed `__init__`/`@init` (kept `def Type()` sugar);
  primitive/integer-literal receivers. Full `go test ./src/...` green; emulator
  real-self-loader 5/5; CUSA boot SIGSEGV unchanged.

PLANNED (in priority order):
1. **Resolver unification** (the highest-leverage structural fix). Today name/type
   resolution is re-derived independently by the analyzer, the LLVM backend
   (`resolveTypeExpr`, bare-name only), and the tree-walking interpreter (`lookupValue`,
   no namespace/using/import). Consequence: a namespaced/imported TYPE resolves in
   analysis + signatures but FAILS at codegen as a bare local annotation / struct literal
   ("unknown type"); the interpreter can't resolve namespaced names at all. Fix: the
   analyzer records the resolved target (qualified name / symbol / type) on the node, and
   the backend + interpreter CONSUME it instead of re-resolving. This unblocks modules
   end-to-end.
2. Construction model: DONE as **coexistence** (not removal). A probe found ~96k
   positional `Type(...)` constructions in the emulator alone (mostly generated NID
   tables), so removing positional construction in favor of braces-only is infeasible.
   Instead the implicit all-fields positional form now COEXISTS with custom
   `def Type(...)` constructors — defining a custom ctor no longer shadows `Type(a, b)`
   (analyzeInitHookStructConstructor returns "not handled" on no overload match and
   falls back to all-fields construction). `Type{…}` remains the named default.
3. `.`/`::` split + dot-notation type args. DONE. Dot-notation now accepts explicit
   type args (`recv.method[T](args)`). For the `.`/`::` split: the codebase already
   uses `::` overwhelmingly (~5.6k uses) and dotted qualified types ~never (~2), so
   rather than a breaking deprecation of `Geo.Point`, `Foo.bar`/`Foo.bar()` on a
   namespace now gives a clear "use `Foo::bar`" diagnostic instead of "undefined
   identifier Foo". `.` = value members, `::` = namespaces.
4. Drop `@method`. DONE (commit daecc5e5). All 73 annotations removed from
   builders/collections/heap/names; overloaded methods are plain globals. The
   final real bug was in the BACKEND: resolveCallTarget/directCallTarget resolved a
   called ident via GlobalScope only, so a local function-value variable shadowing a
   same-named global (frontend_lexer_core's `is_empty` local vs global `def is_empty[T]`)
   resolved to the global generic and failed type-param binding; fixed by consulting
   lookupBinding first for function-typed locals (the backend analogue of the analyzer
   shadowing fix 27e019a5). The `@method` annotation and UFCS-only symbol plumbing
   have now been removed; the historical diagnosis below is kept for context.

   DIAGNOSIS (measured by making `@method` inert + running the suite): the
   blocker is NOT a handful of renames. `@method` (UFCS-only) is masking real
   resolution ambiguities — dropping it breaks the stdlib in subtle ways:
   - Wrong overload selection: a call like `clear[K, T](table.items)` resolves to
     the first-registered global `clear` (an old builder clear overload, 1 type-arg) instead
     of `IndexMap.clear` (2 type-args). ROOT CAUSE (corrected): bare-ident free-call
     overloading already disambiguates by arg type — the bug was that the EXPLICIT
     type-arg form `name[TypeArgs](args)` parses as a SpecializeExpr wrapping the
     ident, which skipped rewriteFreeCallReceiverOverload entirely and latched onto
     the primary overload. FIXED: rewriteFreeCallReceiverOverload now unwraps the
     SpecializeExpr, disambiguates by receiver type, and re-applies the type args to
     the rewritten FieldExpr (TestRunCLIExplicitTypeArgsOverloadResolvesByReceiverType).
   - Local-vs-global conflicts: a parameter/local named `builder` must shadow a same-named
     global generic function `def builder[T](Arena&)`. ROOT CAUSE: binding the param
     into a typed local recorded the init expr;
     reading the local re-resolved `builder` via functionValueTypeForExpr, which —
     after finding the (non-function) local symbol — fell through to lookupVisibleGlobal
     and mis-bound the local to the global function's type. FIXED: functionValueTypeForExpr
     now short-circuits (returns not-a-function-value) once the name resolves to a local,
     never consulting the global (TestRunCLILocalParamShadowsSameNamedGlobalFunction).
   - Duplicate definitions: no longer applicable. The standalone builders runtime
     fixture and the old builder wrapper surface were removed; `darray[T]` is the
     construction surface.
   STATUS (measured 2026-06-03): with `@method` made inert, the stdlib now compiles
   with ZERO `.elisa` errors — only 3 fixture tests fail, and on inspection they are
   NOT 3 independent code bugs but two consequences of the `@method` -> non-UFCSOnly
   transition (the actual `@method` removal will trigger both):
   - SYMBOL-NAME mangling. Two parts:
     * FORMAT (DONE, commit dbc6af70): ReceiverOverloadSymbolName mangled the receiver
       via TypeIdentityKey = `%T:%s`, leaking the Go runtime type as `semantic_RefType_`
       into emitted names. Switched to the receiver's `String()` (the clean scheme
       mangleGenericType already uses), so secondary-overload names are now receiver-based
       rather than Go-runtime-type-prefixed. Unique per receiver; no duplicate-symbol link
       errors. Tests updated.
     * ORDER-DETERMINISM (PENDING, belongs in the drop session): which overload keeps the
       clean BARE name (`set__...`) vs gets `ovl__...` is registration-order-dependent
       ("first registered keeps bare"). Dropping `@method` changes overload-set membership
       and flips which one is bare (TestRunCLICompilesFixtureProgramsToLLVM/stable_symbol_table
       expects IndexMap.set bare). Making the bare-name choice order-independent would change
       a broad swath of emitted names under `@method` ON too (churn + emulator link risk for
       no present benefit), so it's deferred to the drop session where names change wholesale
       and expectations get regenerated anyway.
   - INTERFACE-path specialization gap (partly a probe artifact). Both lexer fixtures
     fail with "missing specialization binding for type parameter T in is_empty"
     (llvm_specialize.go:27). NOT reproducible in isolated source (UFCS or free-call,
     with/without the const-param sibling overload — all pass). The trigger is the
     checked-in `collections.elisai` interface, which under the probe is STALE
     (generated with `@method` ON; declares `extern is_empty[T]` + `extern
     is_empty[T, N: usize]`). A real drop regenerates all `.elisai` interfaces without
     `@method`, so this likely resolves on regeneration — verify, don't assume.
   So (a) is moot, (b)+(c) DONE, and the overload-mangling FORMAT is now clean (dbc6af70).
   Remaining before dropping `@method`: (1) make the bare-name overload choice
   order-independent; (2) strip the `@method` annotations from stdlib source;
   (3) regenerate the `.elisai` interfaces; (4) update the 3 fixtures' expectations and
   confirm the is_empty specialization resolves. Keep `@method` until then — full
   `go test ./src/...` (which compiles the stdlib) is the gate.

## Known inconsistencies (audit — keep as the regression checklist)

- **Resolver divergence** (HIGH): LARGELY FIXED (2026-06-10). The backend resolves
  type names through `lookupVisibleNamedType` (namespace candidates + unique-suffix
  fallback, mirroring `lookupVisibleGlobalSymbol`) at the enum/tree/const-enum
  constructor chokepoints, and the interpreter resolves namespaced struct literals.
  Match/is patterns canonicalize their enum name through the visible-name candidates
  (`canonicalizeMatchEnumName`), so `Form.Circle(...)` arms match a `Shapes.Form`
  scrutinee under `using Shapes`. REMAINING: the tree-walking interpreter has no enum
  variant construction at all (pre-existing, also fails without modules).
- **`.` vs `::`** (MED): FIXED. Expression qualified names consume only `::`
  (`parseQualifiedIdentNameAfterFirst`), so `Shapes::Form.Circle` is namespace
  qualification + member access. Qualified construction works: `Geo::Point(3, 4)`,
  `Geo::Point{x: 1}`, `Shapes::Form.Circle(r: 2)`. `Foo.bar()` on a namespace still
  gets the "use `Foo::bar`" diagnostic.
- **Construction overlap** (MED): declaring any `def Type()` shadows the implicit
  all-fields positional `Type(a,b)` ("no matching __init__"); 1-arg vs multi-arg take
  different paths; brace is named-only. Fixed by item 2.
- **Diagnostics** (LOW): private-access failures now report `"X" is private to module
  "Y"` instead of "undefined identifier"/"unknown type". Cryptic resolver-order errors
  remain; runtime numeric-suffix warning leak (separate spawned fix).

## Visibility model (landed 2026-06-10)

Modules are **public by default**; `private`/`public` inside a module is the hiding
mechanism (axis 3 above). Three equivalent spellings, all enforced cross-namespace via
`canAccessPrivateName`:

- **Per-decl prefix**: `private def hidden() …` inside a module.
- **Flat section label**: `private:` / `public:` switches the visibility of subsequent
  decls in the same block (until the next label or end of block).
- **Indented section block**: `private:` / `public:` followed by an indented decl block
  applies only to that block; the surrounding default resumes after it.

### Visibility is RELATIVE (revised 2026-09-18)

`public` does not mean "public to the world" — it means **as visible as the module that
declares it**, the way F# and Rust define it. Two rules follow, and together they replace
the old "a `private module` makes its members private" default:

1. **A mark applies to the declaration it is written on, and stops there.** A `private:`
   section or a `private` prefix that covers a nested `module` / `const module` marks
   THAT MODULE, not the members inside it. A module body starts again at its own default
   (public), because the section belongs to the module that wrote it, not to the one it
   wraps (`Parser.parseModuleBody` resets `currentVisibility` at the boundary).
2. **A qualified access checks every module on the path**, not just the leaf
   (`privateModuleOnPath`). `Outer::Hidden::helper` needs `Outer.Hidden` to be reachable
   as well as `helper`, so a public member of a private module stays behind the module.
   When a module blocks the path, the diagnostic names the MODULE — that is the door the
   caller has to be let through, and reporting the member behind it as well would be two
   errors for one cause.

Reachability itself is unchanged: `canAccessPrivateName` grants the owning namespace and
its DESCENDANTS, never its ancestors. What changed is what gets marked. The old rule
pushed the mark inward, which made every constant of a nested `const module` private to
that const module — so even the parent that declared it could not read one:

```elisa
module MazeGame:
    private const module Tune:        # Tune is private to MazeGame ...
        START_LIVES: i64 = 3          # ... and its members are public WITHIN Tune

    def lives() -> i64:
        return Tune::START_LIVES      # fine: MazeGame can see Tune

def main() -> i64:
    return MazeGame::Tune::START_LIVES   # refused: "MazeGame.Tune" is private to "MazeGame"
```

A module private at FILE scope has no enclosing module to be private to, so it gates
nothing inside the compilation unit — the same answer F# and Rust give at the namespace
or crate root. Mark the members themselves to hide them.

(The parser records only EXPLICIT marks in `DeclVisibility`; `declIsPrivate` gives an
explicit mark precedence over the enclosing default, which is what lets a `public:`
section inside a `private module` publish a member as far as the module itself reaches.)
