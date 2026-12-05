# 129 — Which declaration a name means when imports are involved

> Status: **rule, decided.** Stage0 does not follow it everywhere yet: in a type position it
> prefers an import over a top-level declaration, it does not prefer a selective import over a
> wildcard import, and it reads a default argument where the function is called. Those are
> bugs to fix. Stage1 documents the same rule in
> docs/language/types_and_control_flow/imports.md.

A name such as `Mode` can be declared in several places and also brought in by imports:

- `using Source::Mode` is a **selective import**: it brings in the one name `Mode`.
- `using Source` is a **wildcard import**: it brings in every public name of `Source`.

When code uses the bare name, it is looked up in this order. The first step that finds the
name decides; later steps are not consulted.

1. **Declarations on the way out.** First the module the code is in, then each module around
   it, then the top of the file. The nearest declaration wins.
2. **A selective import.** Only when no declaration in step 1 has the name.
3. **A wildcard import.** Only when no declaration and no selective import has the name.

An import counts in the module it is written in and in every module inside it. Two visible
imports of the same kind that supply different declarations are an error, however far out
each is written: two wildcard imports that both supply `Mode`, or two selective imports of
`Mode` from different modules, are refused as ambiguous.

The order is the same wherever the name is used: as a value, as a type, and in a default
argument. A default argument is read in the module where its function is declared, not where
the function is called.

```elisa
module Colors:
    public:
        const enum Mode of i64:
            High = 33

module Sizes:
    public:
        const enum Mode of i64:
            High = 44

const enum Mode of i64:
    High = 55

module Painter:
    using Colors::Mode   # selective import
    using Sizes          # wildcard import

    # The top-level `Mode` is a declaration on the way out from Painter, so it wins over
    # both imports: this returns 55.
    def level(value: i64 = Mode.High.i64()) -> i64:
        value
```

Without the top-level `Mode`, the selective import would win and `level()` would return 33.
Without that too, the wildcard import would give 44.

Imports can also go through a module alias: `using Alias` and `using Alias::Name` import from the module the alias names.
