# Changelog

All notable changes to this repository should be documented in this file.

## Unreleased

### Highlights

- Postfix shorthand casts like `value.i64()` now dispatch to visible `__cast__` hooks when an exact source-to-target hook exists, with permission-aware semantic analysis and LLVM lowering.
- Tree `rewrite value as Root:` expressions now provide a transform-oriented spelling for bottom-up tree reconstruction, including exact type preservation across heterogeneous tree families.
- Exact tree members now support record-update syntax like `node{left, right}` plus contextual `default` inside exact `rewrite` arms, so common tree edits can reuse the same surface as ordinary records.
- Packed-enum `common:` fields can now opt into side-table storage via `@storage(side_table)`, including end-to-end runtime/backend support and ABI validation.
- `@test` functions may now declare `Abort.*` permissions, which keeps panic/assert-heavy compiler fixtures valid without opening the door to unrelated declared permissions.
- The Lua frontend experiment now ships with a storage-layout benchmark harness that compares the checked-in side-table layout against a temporary inline-control variant.
- First-class `refstorage` / `refstate` generics now work end to end across parsing, semantic analysis, specialization, exports, LLVM lowering, and C header generation.
- Concrete export wrappers such as `keep_handle[heap, &]` now parse and lower correctly, including stable public header emission for concrete qualifier-specialized exports.
- A compile-checked showcase for the feature now lives at `Code/test_programs/ref_qualifier_generics.elisa`.
- Frozen-store projection APIs are now effectively complete across the current semantic and packed-ABI backend matrix, including wrapper continuity, decode-once reuse for projected frozen common-field reads, and correct decode-cache invalidation after projected mutation.
- Frozen packed enums now support dense node-key side tables through `NodeKey[Enum]`, `NodeTable[Enum, T]`, `dense_key(...)`, `node_table_fill.specialize[...]()`, `frozen[key]`, `table[key]`, and `table.values`.

### Added

- Resumable effect handlers: a clause that takes `Effects::Resume[Reply, Answer]` receives the rest of the computation and may resume, cancel or store it. `std:effects.elisa`, `std:generators.elisa`, `std:scheduling.elisa` and `std:parking.elisa` come with it. See `docs/130-resumable-effects.md`.
- Postfix shorthand cast-hook resolution for `expr.TargetType()` syntax when a visible `def __cast__(value: Source) -> Target` hook matches exactly.
- Tree `rewrite` expressions, backed by existing fold analysis and LLVM helper lowering, with named child bindings typed as the corresponding rewritten child edge.
- Exact tree-member record updates via existing brace-update syntax, including explicit-owner forms like `new[owner] node{...}`.
- Contextual `default` expressions inside exact tree `rewrite` arms, including rebuilds for scalar, child, and `children` fields.
- Side-table packed common-field storage via `@storage(side_table)` on `packed enum` `common:` fields.
- Lua frontend storage benchmark tooling:
  - `Code/benchmarks/lua_frontend_bench.c`
  - `compiler/scripts/run_lua_frontend_storage_benchmark.py`
- First-class generic parameter kinds for pointer storage and pointer proof state:
  - `refstorage name`
  - `refstate name`
- Named symbolic pointer qualifiers such as:
  - `store T&[state]`
  - nested forms like `store T&&[state]`
- Concrete qualifier literals for generic specialization:
  - refstorage: `any`, `heap`, `stack`, `static`
  - refstate: `&`, `?`, `!`
- End-to-end compiler support for qualifier generics across:
  - AST
  - parser
  - semantic type resolution and substitution
  - function specialization and call-site inference
  - LLVM lowering and generic mangling
  - export analysis and C header generation
  - CLI/type formatting
- Regression coverage for:
  - postfix cast-hook AST printing, LLVM emission, duplicate/misuse rejection, and arrow-cast non-dispatch
  - packed side-table common-field lowering and ABI/error cases
  - `@test` functions that declare `Abort.Panic` while rejecting non-`Abort` declared permissions
  - named qualifier parsing
  - nearest-`&` state attachment
  - qualifier-generic call inference
  - qualifier-specialized LLVM lowering
  - concrete export/header behavior
- Frozen packed dense-node-table helpers for:
  - exact frozen-store-root key provenance
  - `NodeKey` / `NodeTable` builtin carrier typing
  - direct backend lowering of `node_table_fill`
  - canonical + legacy packed-ABI dense-key indexing
  - `table.values` optimization facts

### Fixed

- Names bound to part of a value now keep where that part's storage lives, so storing or returning one past its region is refused. This covers payloads of a parameter or mutable enum, `as` names, `or` conditions and or-patterns, optional matches, catch values, value blocks, tuple results and loops over tuples, closures called by name, passed as arguments or kept in fields, and a `match` value whose first arm lives longer than another. Each was accepted before and read freed memory. Regression: `src/semantic/bound_part_region_escape_test.go`.
- A function that pushes a struct literal built from scalar fields of a parameter (`rows.push(Row{line: source.line})`) no longer counts as storing that parameter, so callers may pass shorter-lived rows. Reading a scalar into an existing value, pushing a scalar element, or inserting into a dict after reading its arguments no longer invalidates views of the source either. Regression: `src/semantic/region_store_flow_scalar_push_test.go`, `src/semantic/dict_value_ref_insert_test.go`.
- A call tested by `is` (`if first(m) is got:`) is analyzed once. Its branch analyzed it again, which repeated the call's mutable borrow and could refuse the bound name as invalidated. Inferring a callee's summary in the middle of a caller no longer leaves the callee's local borrows live in the caller, where a parameter of the same name gave a false "mutable alias" (`if m.get(k) is v:` on a `mutable dict` outside `main`). Regression: `TestCallTestedByIsIsNotAnalyzedAgainInItsBranch`, `TestLazySummaryKeepsCallerAliasState`.
- A local array grown through a second name (`r = items`, a reference parameter) and then through its own name no longer aborts with "not the tail allocation": both names grow one stack. Regression: `src/aliased_parameter_growth_runtime_test.go`.
- On WebAssembly, plain and `extern` functions can be called through function values. Every other one was taken for a closure and stopped with `function signature mismatch`. See `docs/08-ffi-and-c-bindings.md`.
- On x86, an `extern` C function used as a function value no longer crashes when the C compiler placed it at an odd address. See `docs/08-ffi-and-c-bindings.md`.
- An array that one call builds and the next is handed directly now lives where that second call puts it: in what it returns (`return same(made())`) or in its caller's container (`keep(kept, clone(sent))`). It was freed on return before. A value kept in two containers is refused, as it can be built in only one region. Regression: `src/forwarded_storage_runtime_test.go`.
- A call through a function value now passes and returns aggregates of 1 KiB or more through memory, as a direct call does. The callee read unrelated memory before. Regression: `src/large_function_value_calls_runtime_test.go`.
- A struct with two or more by-value fields of its own type (`left: Node`, `right: Node`) no longer hangs semantic analysis after the `cannot contain ... by value` diagnostic. Field-recursive type walks are bounded by depth only, so they visited 2^256 nodes; the fields that close a by-value cycle now get the invalid type once the cycle is reported. Generic structs that name an instance of themselves by value (`left: Node[T]`, `left: Node[Box[T]]`) are now rejected with the same diagnostic instead of overflowing the Go stack or hanging. Nesting through a type parameter (`Wrap[Wrap[i64]]`) stays legal.
- A plain `assert(COND)` statement (no `by:` proof block) now lowers correctly instead of crashing with `unknown identifier "assert" during LLVM lowering`. The analyzer already treated it as a first-class assertion — discharging COND through the proof ladder and recording it as a downstream flow fact — but the LLVM backend fell through to ordinary call emission and failed to resolve the reserved `assert` identifier as a callee. The backend now special-cases the asserted-call form exactly like `assert … by:`: a debug-gated runtime check (panics on a false condition at `-O0`) that is erased at higher opt levels. This also makes the verifier's own "add `assert(...)` before the call" suggestion actionable. Regression: `src/plain_assert_lowering_runtime_test.go`.

### Changed

- `@test` annotations now permit declared `Abort` permissions while continuing to reject other declared permission families.
- Explicit casts (`expr.cast[T]`, legacy `.cast[T]()`, and `expr -> T`) continue to use ordinary cast rules even when a postfix `__cast__` hook exists; only postfix shorthand dispatches to hooks.
- Packed-enum layout computation, runtime helpers, and LLVM lowering now support `common:` fields stored in side tables as well as inline words.
- Mixed generic argument order is now declaration order for:
  - ordinary type parameters
  - `refstorage`
  - `refstate`
- Export specialization parsing now accepts generic literal args like `keep_handle[heap, &]`.
- Call inference now binds `refstorage` and `refstate` parameters from concrete argument types.
- Export type validation now rejects unresolved qualifier-parameter types at the C ABI boundary.
- Frozen packed projections now have explicit regression coverage across direct, helper-wrapped, helper-indexed, nested rebased helper-indexed, and nested wildcard rebased helper-indexed carriers. The validated matrix now covers repeated direct common-field reads, projected reassignment invalidation, and repeated matched-child common-field reuse under `in frozen:` lowering.
- Frozen packed helper analysis now tracks exact-store provenance for dense node keys and fixed-size side tables, and the backend lowers `node_table_fill` directly through `arena_alloc` + `arena_da_fill` instead of a user-visible wrapper.

### Compatibility

- Existing anonymous aggregate-state syntax remains supported.
- `region` and `permission` parameters are not part of explicit generic specialization order.
- Legacy nullable-array syntax like `&?[COUNT]` still parses as before; named refstate syntax only attaches on direct `&[name]`.

### Documentation

- `compiler/README.md` now documents the latest postfix cast-hook surface and the Lua frontend storage benchmark harness.
- Expanded `docs/useful_language_features/18-current-surface-ergonomics.md` with the current implemented surfaces for `do:` blocks, `defer`, index fallback, store/dict sugar, explicit `parallel for`, char literals, and the newer loop/control-flow ergonomics.
- Expanded `docs/useful_language_features/18-current-surface-ergonomics.md` with tree exact-update syntax and contextual `rewrite ... default` examples.
- Documented tree `rewrite` as the transform-oriented spelling for same-root bottom-up tree folds.
- Added `docs/useful_language_features/19-static-interfaces-extension-methods-and-ufcs.md` as the implemented reference for protocols, extension methods, UFCS rewriting, safe call chaining, and the preferred generic specialization surface.
- Added `docs/useful_language_features/20-annotations-and-compile-time-hints.md` as the implemented reference for current layout annotations, packed-layout annotations, function codegen hints, guard annotations, and branch hints.
- Expanded `docs/useful_language_features/08-region-checkpoints.md` to cover the current `scope`, named checkpoint, grouped checkpoint, and rollback-block statement surface in addition to region-local checkpoints.
- Updated `docs/useful_language_features/17-iterators-and-for-in-mini-spec.md` so it no longer reads as if the current explicit `parallel for` feature is still purely deferred.
- Expanded `compiler/README.md` with a compact syntax cheat sheet plus current `.elisai`, `project.json`, and `.elisalib/manifest.json` workflow documentation.
- Expanded `compiler/README.md` with current test annotation, test-runner, filter, and helper emit-mode documentation, including `deps-json` and the distinction between listing, runner-generation, and direct test execution modes.
- `Code/elisacore_lua/README.md` now reflects the current parser/export surface, side-table packed-span layout, and benchmark entry points.
- Expanded pointer typestate documentation in:
  - `docs/useful_language_features/02-pointer-typestate-practical.md`
  - `docs/useful_language_features/03-pointer-typestate-formal.md`
  - `docs/useful_language_features/07-export-and-c-abi.md`
- Added a compile-checked end-to-end feature example at:
  - `Code/test_programs/ref_qualifier_generics.elisa`
- Added a human-readable frozen packed-projection completeness note to `compiler/README.md`.
- Documented the dense frozen packed node-table helper surface in `compiler/README.md`.

### Verification

- Verified with a full compiler test sweep:
  - `cd /Users/torarinbjarko/Documents/FSharpProjects/Elisa core/compiler && go test ./...`
