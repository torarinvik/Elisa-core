# Working on the Stage0 compiler

Start with the [repository README](../README.md) for prerequisites and a first Elisa program. See the [language and CLI notes](language-and-cli.md) for syntax examples, project manifests, and benchmark recipes.

## Source layout

| Path | Purpose |
| --- | --- |
| [`src/`](src/) | CLI, lexer, parser, semantic analysis, and LLVM code generation |
| [`src/backend/llvm/`](src/backend/llvm/) | LLVM C API bindings and C helpers; the rest of the code generator makes no cgo calls of its own |
| [`cmd/compilereuse/`](cmd/compilereuse/) | Compile-output reuse program for Stage0 builds; the logic is in [`internal/compilereuse/`](internal/compilereuse/) |
| [`runtime/elisacore_std/`](runtime/elisacore_std/) | Elisa runtime and standard library |
| [`test/`](test/) | Go-based compiler fixture suites |
| [`../Code/test_programs/`](../Code/test_programs/) | Elisa programs used by integration tests |
| [`scripts/`](scripts/) | Build tooling, validation, and benchmark drivers |
| [`githooks/`](githooks/) | Optional local Git hooks |

The runtime entry point is [`elisacore_runtime.elisa`](runtime/elisacore_std/elisacore_runtime.elisa).

## Build and test

Run these commands from `compiler/`.

| Command | Purpose |
| --- | --- |
| `make build` | Build the worktree-local compiler at `bin/elisac` |
| `make test` | Run the fast compiler and fixture suites |
| `make test-prover` | Run semantic analysis and SMT solver tests |
| `make test-full` | Run all tests, including the slower native integration tests |
| `make help` | List supported Make targets |

Build and install targets give a rebuild after edits five seconds of wall-clock time, and a cold-cache build a one-hour guard; `scripts/rebuild_deadline.py` tells them apart, and the default targets ask it from inside the guarded build while the build lists its inputs. The compiler binary keeps Go's symbol table but no DWARF debug information, and on Linux it is linked with lld whenever the C compiler finds `ld.lld`. To use a specific Z3 executable, set `ELISA_Z3` at runtime. See the [incremental build design](../docs/117-incremental-build-system.md) for compiler cache details.

`make build`, `make install`, and the install hook compile through `cmd/compilereuse`, passed to the Go command as `-toolexec`. It reuses a package's compiled archive when the package's own inputs are unchanged and the export data of everything it imports is unchanged, so an edit inside a function body recompiles only the edited package. Its cache lives next to `GOCACHE` in `elisa-compile-reuse`, and the provenance receipt records that the build used it. Set `ELISA_COMPILE_REUSE=0` to build without it (the receipt then records `none`), `ELISA_COMPILE_REUSE_VERIFY=1` to compile every reused package anyway and fail on any byte difference, or `ELISA_COMPILE_REUSE_LOG` to a file path to log each decision. Edits that add or remove lines, or change a declaration, change the edited package's export data and still recompile its importers. `go test` and direct `go build` do not use it.

The [contributor instructions](../AGENTS.md) cover source-file size and rebuild timing.
