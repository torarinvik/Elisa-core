# Repository instructions

Read and apply the [Elisa language design principles](DESIGN_PRINCIPLES.md)
when changing the language, compiler, runtime or standard library.

- Keep every source file at or below 600 lines. Split larger files by responsibility.
- Do not commit temporary scripts or temporary documentation.
- Apply a 5-second wall-clock timeout to every Stage0 or Stage1 compiler rebuild after edits, including rebuilds triggered by scripts and Git hooks. If a rebuild times out, profile and optimize it before retrying under the same limit. Measure incremental rebuilds after edits with existing compiler caches.
- Cold-cache builds are exempt from the 5-second limit and run under a one-hour guard instead: the first build of a tree, and builds after a toolchain upgrade or a cleared cache. `compiler/scripts/rebuild_deadline.py` decides which applies to a Stage0 build.
