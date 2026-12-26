# Elisa compiler — test ergonomics.
#
# WHY THIS EXISTS: `go test ./src/...` is usually several minutes. 97% of that is ONE package
# (elisacore/src, ~453s) whose ~186 "runtime" tests each take an Elisa program all the
# way to a native binary (LLVM -> clang link -> execute). Every other package is <=10s
# or cached. So the fast inner loop is "run the dedicated packages, NOT ./src/...".
#
# Use `make test` (fast, ~12s) or `make test-semantic` (~10s, the verification/prover
# blast radius) while iterating. Run the full suite ONLY before committing: `make test-full`.

.DEFAULT_GOAL := test

# Z3: the SMT solver the prover runs. Default is `z3` from PATH. Point it at your own build with
# `make build Z3=/opt/z3/bin/z3`; the path is baked into the binary. At run time ELISA_Z3
# overrides it. A missing solver never weakens checking: obligations it would prove stay unproven.
Z3 ?= z3
GO_LDFLAGS := -X elisacore/src/smt.DefaultBinary=$(Z3)
# Receipt-backed Stage0 builds keep executable identity independent of VCS
# metadata. Set ELISAC_BUILD_VCS=true to force a direct Go build instead; every
# direct build embeds VCS metadata because it has no content receipt.
ELISAC_BUILD_VCS ?= false
# ELISAC_FULL_DEBUG=true keeps cgo's full -g for the LLVM wrapper layer. The default is
# line tables only (src/backend/llvmnative/llvm_wrapper_debug_lines.go), which is faster to compile.
# A full-debug build goes through the direct go-build path because the provenance recipe
# has no tag input.
ELISAC_FULL_DEBUG ?= false
GO_TAGS := $(if $(filter true,$(ELISAC_FULL_DEBUG)),-tags elisac_full_debug,)

# The bundled helper binds the default Stage0 product to the exact Go-selected
# inputs without making a sibling self-host checkout part of the build recipe.
# Explicit custom solver/linker/VCS builds keep their separate direct Go path.
ELISA_STAGE0_PROVENANCE_SCRIPT ?= $(CURDIR)/scripts/stage0_provenance.py
ELISA_STAGE0_TIMEOUT_SCRIPT ?= $(CURDIR)/scripts/run_with_timeout.py
# A rebuild after edits gets five seconds; a cold-cache build gets a one-hour guard.
ELISA_STAGE0_DEADLINE_SCRIPT ?= $(CURDIR)/scripts/rebuild_deadline.py
PYTHON_BIN ?= python3

# LLVM for cgo: the newest LLVM installed (scripts/newest_llvm_config.sh), or LLVM_CONFIG
# when the caller names one. Unless the caller set CGO_CFLAGS/CGO_LDFLAGS, the direct Go
# build below is pointed at that toolchain, with an rpath so the binary finds libLLVM
# without LD_LIBRARY_PATH. The supervised build uses the #cgo lines in src/backend, which
# list each platform's LLVM locations newest first. Mirrors Elisa-compiler's platform.sh.
LLVM_CONFIG ?= $(shell "$(CURDIR)/scripts/newest_llvm_config.sh")
ifneq ($(strip $(LLVM_CONFIG)),)
# Homebrew's llvm-config reports a versioned Cellar path that an upgrade deletes. Use the
# installation's stable prefix (the directory above llvm-config) when it holds LLVM itself.
LLVM_PREFIX := $(abspath $(dir $(LLVM_CONFIG))..)
LLVM_INCLUDE_DIR := $(if $(wildcard $(LLVM_PREFIX)/include/llvm-c),$(LLVM_PREFIX)/include,$(shell $(LLVM_CONFIG) --includedir))
LLVM_LIBRARY_DIR := $(if $(wildcard $(LLVM_PREFIX)/lib/libLLVM.*),$(LLVM_PREFIX)/lib,$(shell $(LLVM_CONFIG) --libdir))
ifeq ($(origin CGO_CFLAGS),undefined)
export CGO_CFLAGS := -O2 -g -I$(LLVM_INCLUDE_DIR)
endif
ifeq ($(origin CGO_CXXFLAGS),undefined)
export CGO_CXXFLAGS := -O2 -g -I$(LLVM_INCLUDE_DIR)
endif
# MSYS2 names LLVM's import library after its version (libLLVM-23.dll.a), so the Windows
# #cgo lines give only the directories and the library comes from llvm-config here.
# Windows has no rpath; the LLVM DLL is found beside clang on PATH.
ifeq ($(OS),Windows_NT)
LLVM_WINDOWS_LIBRARY := $(shell $(LLVM_CONFIG) --link-shared --libs)
ifeq ($(origin CGO_LDFLAGS),undefined)
export CGO_LDFLAGS := -L$(LLVM_LIBRARY_DIR) $(LLVM_WINDOWS_LIBRARY)
endif
else ifeq ($(origin CGO_LDFLAGS),undefined)
export CGO_LDFLAGS := -L$(LLVM_LIBRARY_DIR) -Wl,-rpath,$(LLVM_LIBRARY_DIR)
endif
endif

# The supervised build starts from an empty environment so only declared inputs reach
# Go. The tools, the cgo flags and the choice of Go toolchain are declared inputs (the
# provenance records them), so a caller's own are passed on. Freshness checks compare them
# too: set them persistently with `go env -w CC=gcc CXX=g++` so every check sees the same.
STAGE0_FORWARDED_VARIABLES := GOTOOLCHAIN GO_EXTLINK_ENABLED CC CXX FC AR LD PKG_CONFIG
STAGE0_FORWARDED_VARIABLES += CGO_CFLAGS CGO_CPPFLAGS CGO_CXXFLAGS CGO_FFLAGS CGO_LDFLAGS
# The build runs Go's compiles through cmd/compilereuse (internal/compilereuse explains when it
# reuses an archive). These switches change no output: ELISA_COMPILE_REUSE=0 builds without
# it, VERIFY=1 compiles anyway and fails on a difference, and LOG names a file that records
# each decision.
STAGE0_FORWARDED_VARIABLES += ELISA_COMPILE_REUSE ELISA_COMPILE_REUSE_VERIFY ELISA_COMPILE_REUSE_LOG
STAGE0_FORWARDED_ENVIRONMENT := $(foreach variable,$(STAGE0_FORWARDED_VARIABLES),$(if $(filter environment command,$(origin $(variable))),'$(variable)=$($(variable))'))
# On Windows the link flags carry the LLVM library itself, so they are always passed on.
ifeq ($(OS),Windows_NT)
STAGE0_FORWARDED_ENVIRONMENT += $(if $(filter file,$(origin CGO_LDFLAGS)),'CGO_LDFLAGS=$(CGO_LDFLAGS)')
endif
STAGE0_CLEAN_ENVIRONMENT = env -i HOME="$$HOME" PATH="$$PATH" TMPDIR="$${TMPDIR:-/tmp}" LANG=en_US.UTF-8 $(STAGE0_FORWARDED_ENVIRONMENT)
# The deadline is decided in the environment the build runs in: Go's cache keys cover it.
# The supervised build decides itself, while it lists its inputs, whether its cache is cold
# (scripts/rebuild_deadline.py). Its guard gives it the rebuild limit from the start, and the
# cold-build limit once the build asks for it before compiling. The limits are rebuild_deadline.py's.
STAGE0_REBUILD_SECONDS := 5
STAGE0_COLD_BUILD_SECONDS := 3600
STAGE0_SUPERVISED_GUARD = "$(PYTHON_BIN)" "$(ELISA_STAGE0_TIMEOUT_SCRIPT)" $(STAGE0_REBUILD_SECONDS) --extended-seconds $(STAGE0_COLD_BUILD_SECONDS) --grace-seconds 0 -- $(STAGE0_CLEAN_ENVIRONMENT) ELISA_REBUILD_SUPERVISED=1 ELISA_REBUILD_EXTENDABLE=1
STAGE0_DIRECT_DEADLINE = "$(PYTHON_BIN)" "$(ELISA_STAGE0_DEADLINE_SCRIPT)" --root . -- $(GO_TAGS)

# Fast packages: everything EXCEPT the heavy elisacore/src package. ~12s cold, instant cached.
# Includes the fixture suites under ./test/ that are fast (analyzer/lexer-level, no native
# runtime) and green — gating them here stops the silent rot that let removed-syntax and
# stale-contract drift accumulate while nothing ran them. The backend fixture package is
# included now that its region-cleanup ownership regression is fixed.
FAST_PKGS := ./src/semantic/ ./src/smt/ ./src/backend/ ./src/parser/ ./src/lexer/ \
             ./src/interpreter/ ./src/easm/ ./src/frontendir/ ./src/unparse/ \
             ./test/backend/ ./test/semantic/ ./test/lexer/ ./internal/compilereuse/

# test: fast inner-loop suite. The default. Does NOT run the slow ./src native-runtime tests.
# The semantic package takes five minutes on a machine with three cores, and Go's own limit is ten.
.PHONY: test
test:
	go test -timeout 30m $(FAST_PKGS)
	$(PYTHON_BIN) scripts/test_run_with_timeout.py

# test-semantic: tightest loop for verification-engine / prover work (~10s). The src/semantic
# package is the blast radius for analyzer changes (refinements, contracts, SMT discharge, flow).
.PHONY: test-semantic
test-semantic:
	go test ./src/semantic/

# test-prover: semantic + smt together.
.PHONY: test-prover
test-prover:
	go test ./src/semantic/ ./src/smt/

# test-full: THE FULL SUITE — SLOW (the elisacore/src native-runtime tests can exceed
# Go's 10-minute default timeout on a cold or newly upgraded toolchain).
# Run this only as the final pre-commit gate, never in the inner loop.
.PHONY: test-full
test-full:
	@echo ">>> FULL SUITE — slow native-runtime and fixture tests; timeout is 30m. <<<"
	go test -p 1 -timeout 30m ./...

# build: build the local worktree binary.  Keep this target local so compiler
# dogfooding cannot overwrite the user's installed compiler or race another
# worktree.  Use `make install` only when an explicit installation is wanted.
.PHONY: build
build:
	mkdir -p bin
	@if [ "$(Z3)" = "z3" ] && [ "$(ELISAC_BUILD_VCS)" = "false" ] && [ "$(ELISAC_FULL_DEBUG)" = "false" ] && [ "$(GO_LDFLAGS)" = "-X elisacore/src/smt.DefaultBinary=z3" ]; then \
		$(STAGE0_SUPERVISED_GUARD) "$(PYTHON_BIN)" "$(ELISA_STAGE0_PROVENANCE_SCRIPT)" build --root . --binary bin/elisac; \
	else \
		deadline="$$($(STAGE0_DIRECT_DEADLINE))" && \
		"$(PYTHON_BIN)" "$(ELISA_STAGE0_TIMEOUT_SCRIPT)" "$$deadline" --grace-seconds 0 -- go build -buildvcs=false $(GO_TAGS) -ldflags "$(GO_LDFLAGS)" -o bin/elisac ./src && rm -f bin/elisac.provenance.json; \
	fi

# install: explicit opt-in installation for users who really want it.
.PHONY: install
# The binary is `elisac-stage0`, so a command line says which compiler it is
# using next to the self-hosted `elisac-stage1`. There is deliberately no bare
# `elisac`: a script that wants a compiler names its stage.
install:
	mkdir -p "$${HOME}/.elisac"
	@if [ "$(Z3)" = "z3" ] && [ "$(ELISAC_BUILD_VCS)" = "false" ] && [ "$(ELISAC_FULL_DEBUG)" = "false" ] && [ "$(GO_LDFLAGS)" = "-X elisacore/src/smt.DefaultBinary=z3" ]; then \
		$(STAGE0_SUPERVISED_GUARD) "$(PYTHON_BIN)" "$(ELISA_STAGE0_PROVENANCE_SCRIPT)" build --root . --binary "$${HOME}/.elisac/elisac-stage0"; \
	else \
		deadline="$$($(STAGE0_DIRECT_DEADLINE))" && \
		"$(PYTHON_BIN)" "$(ELISA_STAGE0_TIMEOUT_SCRIPT)" "$$deadline" --grace-seconds 0 -- go build -buildvcs=false $(GO_TAGS) -ldflags "$(GO_LDFLAGS)" -o "$${HOME}/.elisac/elisac-stage0" ./src && rm -f "$${HOME}/.elisac/elisac-stage0.provenance.json"; \
	fi
	rm -f "$${HOME}/.elisac/elisac"

.PHONY: help
help:
	@echo "make test          fast inner-loop packages (~12s)        [default]"
	@echo "make test-semantic verification/prover blast radius (~10s)"
	@echo "make test-prover   semantic + smt"
	@echo "make test-full     FULL suite, SLOW (30m timeout; pre-commit only)"
	@echo "make build          build local compiler -> compiler/bin/elisac"
	@echo "make install        explicitly install -> ~/.elisac/elisac-stage0"
