# Elisa language design principles

**Make the safest, clearest way to express an algorithm also the most efficient.**

Use these principles when designing language features, compiler optimizations,
runtime facilities and standard library APIs. When the principles seem to
conflict, look for a better representation or implementation before asking
programmers to accept the trade-off.

## 1. No compromise on efficiency

Programs should pay only for the capabilities they use. Keep allocation,
copying, dispatch and data layout predictable. Compare an abstraction with
the best equivalent hand-written implementation under the same safety
guarantees. Inspect generated code and measure representative workloads.

For example, adding support for suspending effect handlers should leave an
immediate, statically selected handler as cheap as a direct call.

## 2. No compromise on safety

Make invalid states and invalid operations unrepresentable where practical.
Use types, ownership, lifetimes, effects and contracts to establish guarantees
at compile time. Keep necessary runtime checks until the compiler can prove
them redundant. Test both accepted programs and the misuse they must reject.

For example, resuming a one-shot continuation should consume it. The compiler
should reject a second resume and prevent borrowed data from outliving its owner.

## 3. Make programs easy and pleasant to express

Let programmers write the algorithm directly. When several projects repeat
the same bookkeeping, identify the shared operation. Try existing language
features first, then a reusable library abstraction. Extend the language when
it can express or enforce something the library cannot.

Judge the result by reading real code before and after the change. Can a reader
follow the algorithm, see who owns the data and understand where work happens?
Make errors explain what went wrong and how to correct it.

## 4. Make the unsafe boundary as safe as possible

Grant only the specific permission an operation requires. Keep every unrelated
guarantee in force. Isolate unsafe operations behind small, typed interfaces.
Validate inputs at the boundary and document who establishes each invariant.

Permission to perform pointer arithmetic, for example, should grant no authority
to mutate global state or extend a borrow's lifetime.

## 5. Provide escape hatches when absolutely necessary

Keep low-level control available for requirements such as a foreign calling
convention, specialized storage or a hardware instruction. Identify the
concrete requirement that the safe interface cannot meet. Make the escape
explicit and local, state the caller's obligations and show how callers can
return to safe code. Repeated use of the same escape is a reason to revisit
the safe interface.

## Reviewing a design

Use the compiler itself, Elisa Learn, Elisa Agent and Elisa Distributed as
proving grounds. Choose the workloads that exercise the change. For each
significant design decision, show reviewers what changed in a real program.

- Which bookkeeping disappeared, and which costs remain visible?
- How does the generated code compare with the baseline? What did measurements show?
- Which mistakes does the compiler reject? Which checks remain at runtime?
- What must the programmer still guarantee, and how narrowly is that obligation scoped?

Keep regression tests for the properties the design depends on. Apply the
same principles to Stage0 and Stage1. Keep this guide consistent in Elisa-core
and Elisa-compiler.
