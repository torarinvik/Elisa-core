# Protocols, extension methods, and UFCS

This note documents the current implemented surface for compile-time interfaces and receiver-style dispatch.

Like `18-current-surface-ergonomics.md`, this is a practical description of the language as accepted by the current compiler, not a forward-looking proposal.

## Protocols and associated types

Protocols describe compile-time capabilities and associated types.

```elisa
struct BuilderTag:
    tag: int

protocol Builder:
    type Node
    def make(value: int) -> Node

impl Builder for BuilderTag:
    type Node = int

    def make(value: int) -> int:
        return value

def build[B: Builder](value: int) -> B.Node:
    return B.make(value)
```

Current rules:

- `protocol Name:` declares a compile-time capability
- `static interface Name:` has been removed; use `protocol Name:`
- legacy `interface Name:` has been removed; use `protocol Name:`
- protocol members may include associated types and method signatures
- `impl Name for Type:` provides the associated types and methods for one concrete type
- generic parameters may be interface-bounded with `T: InterfaceName`
- associated types are referenced through the bound parameter, for example `B.Node`
- zero-argument protocol methods are still called as ordinary field-style calls such as `B.state()`

Current implementation model:

- ordinary protocol parameters specialize at compile time
- protocol impl members may also carry annotations such as `@derive(...)`
- `override def` is accepted inside impls when the source wants to mark an intended override explicitly

## Deriving record getters

`@derive(fields)` generates missing protocol getters from same-named public
record fields. The generated method borrows the receiver and returns the field
by value. Write `pass` when no associated types or explicit methods are needed.

```elisa
protocol Reading:
    type Amount
    def magnitude(self: Self&) -> Amount
    def valid(self: Self&) -> bool

struct Sample:
    magnitude: i64
    valid: bool

@derive(fields)
impl Reading for Sample:
    type Amount = i64
```

The two getters above have the same bodies as `self.magnitude` and `self.valid`.
Explicit methods take precedence. A missing field, mismatched result, extra
argument or by-value receiver prevents derivation. The portable form uses
top-level declarations, a shared `self: Self&` parameter and copyable fields
with simple named types. Generated methods participate in ordinary protocol
dispatch, including borrowed dynamic calls.

## Borrowed dynamic protocols in Stage0

Use `dyn Scorer` when the program chooses a receiver at runtime. The value
borrows its receiver and carries a pointer to an immutable method table.
Creating it copies neither receiver and allocates no heap storage.
Use `dyn Metrics::Scorer` to name a protocol in another module and
`dyn Metrics::Scorer(&receiver)` to pack its receiver. The module path
selects the same protocol declaration in both forms. Both forms obey
module visibility and require the concrete receiver to implement that declaration.

```elisa
protocol Scorer:
    def score(self: Self&, value: i32) -> i32

struct Offset:
    amount: i32

impl Scorer for Offset:
    def score(self: Self&, value: i32) -> i32:
        self.amount + value

struct Scale:
    factor: i32

impl Scorer for Scale:
    def score(self: Self&, value: i32) -> i32:
        self.factor * value

def evaluate(use_scale: bool) -> i32:
    offset = Offset{amount: 3}
    scale = Scale{factor: 2}
    scorer: dyn Scorer =
        if use_scale:
            dyn Scorer(&scale)
        else:
            dyn Scorer(&offset)
    scorer.score(10)
```

The last call gives 20 for the scale and 13 for the offset. Returning
`scorer` itself would let a local borrow escape and is rejected. Each call
requires the permissions declared by the protocol, even when the selected
implementation uses fewer permissions.

A view can hold receivers of different concrete types. Each element keeps
its own method table and shared borrow. Both receivers must remain live
while the view is in use.

```elisa
def total(scorers: view[dyn Scorer]) -> i32:
    for scorer in scorers |result: mutable i32 = 0| -> result:
        result <- result + scorer.score(10)

def combined() -> i32:
    offset = Offset{amount: 3}
    scale = Scale{factor: 2}
    scorers = [dyn Scorer(&offset), dyn Scorer(&scale)]
    total(scorers[0..<2])  # 33
```

The same rule applies when growing a local registry. For example,
`scorers.push(dyn Scorer(&offset))` retains a shared borrow of `offset`.
Pushing a second scorer keeps the first borrow live. Passing `&offset`
to a function that takes a mutable reference while the registry still
uses it requires an explicit unsafe alias grant.

The native form supports borrowed receivers, fixed scalar and plain record arguments and results,
and error unions with the exact declared result type. Borrowed results,
inherited protocols, generic methods and method contracts
require static dispatch.

### Exclusive receivers

A protocol that declares any method with a `mutable Self&` receiver
requires a writable borrow when packed. The same package can call both
the mutable and shared methods of the protocol.

```elisa
protocol Counter:
    def add(self: mutable Self&, amount: i32) -> void
    def read(self: Self&) -> i32

def update(counter: dyn Counter) -> i32:
    counter.add(4)
    counter.read()
```

The binding `counter` stays immutable. The call to `add` changes the
borrowed object. For a mutable variable `cell` implementing `Counter`,
`update(dyn Counter(&cell))` operates on that same cell. Passing two
packages that borrow the same cell to two exclusive parameters creates
an alias conflict. Copying the package does not copy the cell.

### Fixing an associated type

To expose the associated types, list their concrete types in
declaration order. For example, `dyn Expert[Count]` accepts any concrete
expert with `type State = Count`. The constructor `dyn Expert(&counter)`
infers that binding from the implementation.

```elisa
protocol Expert:
    type State
    def start(self: Self&) -> State
    def advance(self: Self&, previous: State) -> State

struct Count:
    value: i32
struct Counter:
    step: i32
impl Expert for Counter:
    type State = Count
    def start(self: Self&) -> Count:
        Count{value: 0}
    def advance(self: Self&, previous: Count) -> Count:
        Count{value: previous.value + self.step}

def run(expert: dyn Expert[Count]) -> i32:
    state = expert.start()
    expert.advance(state).value
```

An expert whose state is a different record cannot be passed to `run`,
even if its fields match `Count`. This form hides the receiver type and
keeps its state type visible to the caller.

For a value of type `dyn Expert[Count]`, `expert.run()` calls the free
function `run(expert)` using uniform call syntax. A declared protocol
method takes precedence over a free function with the same name.

### Borrowing a region-backed receiver

A borrowed protocol value retains the lifetime of its receiver. A factory
can return `dyn Reader @r` backed by a region supplied by its caller. The
caller can use the package until that region is destroyed. Inferred locals
and aliases keep the same dependency as explicitly annotated bindings.
A factory-local region cannot back a returned borrowed protocol value.
A function that forwards the package to its caller can preserve the
lifetime with the same return-region annotation.

### Moving a resource into a protocol package

Use `reader = dyn Reader(move resource)` for a concrete resource with an
effect-free `__drop__` or a plain record containing only scalar values and
other plain records. Integer-backed `const enum` fields count as scalars.
A record containing a borrowed reference is not plain.
The resulting package is move-only in both cases. A function with parameter
`reader: owned dyn Reader` takes responsibility for cleanup when called
as `consume(move reader)`. A receiver moved from a local lives in the
packing frame.
A helper may take the package by value and return it with `move reader`.
The caller can then use the returned package or pass it on. Forwarding
through helpers preserves the original storage lifetime, so the package
cannot escape the frame that packed the concrete resource.

A tuple can own multiple packages. `move held[0]` transfers just that
element. Scope exit drops the packages the tuple still owns, including
when a continuation is cancelled. Use `left, right = move held` to
destructure an owned tuple into new bindings.

Ordinary records without a user destructor also drop the owned protocol
fields left in scope. To take selected fields, use
`let {first: reader} = move held` or `move held as {first: reader}`.
Owned protocol fields left out of the pattern drop at the destructuring
statement.

A factory can construct a plain record directly in its caller's region and
return it in an owned package.

```elisa
def make[@r](owner: i64& @r, value: i64) -> owned dyn Reader @r can[Memory.Allocate, Abort.Panic]:
    dyn Reader(move new[r] Fixed{value: value})
```

The package stores the address returned by `new[r]`. It adds no receiver
allocation or copy. Use the result while `r` is live. An existing reference
cannot be moved into a package to claim ownership of its referent.
On scope exit the third pointer invokes the concrete destructor. Plain
records share an empty cleanup function within the compilation unit.
Borrowed packages retain their two-pointer layout and cannot be passed
as owned packages. Both stages use the same three-pointer layout for owned values.

The cleanup permission check covers both explicit and inferred effects,
including calls made by the destructor. A handler may resume a consumer
that owns a package. In Stage1, cancelling a suspended consumer runs its
cleanup before releasing the packing frame. The receiver’s backing storage
must stay live until cleanup finishes.

### Handling an effect in a dynamic method

An implementation may install a static handler inside a protocol method.
The protocol method's `can[…]` row must cover the implementation's effects,
including the abstract effect named at the installation. Dispatch selects
the concrete implementation, and the implementation uses its own static
handler.

In Stage0, a caller can also install an immediate handler for a
non-generic effect with fixed value operation signatures. The method
declares the effect and calls its operation normally. A function forwarding
the dynamic call declares that same effect, which lets it receive and pass
along the caller's operation functions. The package keeps the same receiver
and method table across installations. For example, a package passed to
`consume(reader: dyn Reader) can[Adjust]` can be used under two different
`can Adjust with Handler():` blocks, and each call uses the active handler. Copyable value captures and
shared references to those values are supported. Captured callbacks use
stack storage for synchronous calls. A returned closure must install its
own handler when it is invoked.

### Hiding the associated types

Omit the type arguments on an immutable parameter or local binding to
work with different state representations. The consumer can pass the inferred
state back to the same expert without knowing its fields or size.

```elisa
def advance_twice(expert: dyn Expert) -> void:
    initial = expert.start()
    first = expert.advance(initial)
    second = expert.advance(first)
```

Two parameters of type `dyn Expert` have distinct hidden state types.
A state from one cannot be passed to the other, even if both callers
happen to use the same concrete implementation. Use `dyn Expert[Count]`
when the consumer needs to inspect a count or share it between experts.

An immutable loop binding opens a fresh state type on each iteration.
The collection can hold experts with different state sizes and layouts.

```elisa
def run_all(experts: darray[dyn Expert]&) -> void:
    for expert in experts:
        advance_twice(expert)
```

You can also call `start` and `advance` directly on the loop binding.
Keep the hidden state within that iteration. Reassigning the receiver
would break the relationship, so a mutable binding requires explicit
associated types.

A fallible method can return a hidden associated type. For example,
given `start(self: Self&) -> State error[Failure]`, the success
arm below receives a state that belongs to `expert`. The entire error
union cannot be passed to `advance`.

```elisa
def attempt(expert: dyn Expert) -> i32:
    catch expert.start():
        state:
            next_state = expert.advance(state)
            1
        Failure.Empty: 0
```

You can also bind the result to a local with `pending = expert.start()`
and then write `catch pending:`. The success arm retains the same receiver
identity. Handle every declared error or use `error e:` for the remaining
errors. For a fieldless variant, `Empty:` is shorthand for `Failure.Empty:`.

A function returning `i32 error[Failure]` can propagate the error directly.
With the same fallible `start` method, `state = try expert.start()` and
`pending = expert.start()` followed by `state = try pending` give the same
hidden state type. You can also pass the success value directly to
`expert.advance(try expert.start())`. If `start` fails, the call to
`advance` is skipped. Use `state = try expert.start() else return -1`
to handle the failure locally in a function returning `i32`.

The borrowed package still contains two pointers. For protocols with
associated types, each implementation table appends an adapter and a
result size for each method after the direct slots. The adapter receives
the receiver and input addresses, followed by caller-owned output storage.
For a fallible method the final two addresses hold the success payload
and status respectively. The size entry describes the success payload.
The status layout follows from the declared error family.

### Resumable protocol methods

A helper can call a dynamic protocol method from a resumable handler.
The helper and method suspend together. Cancelling the continuation
unwinds both frames and releases the packages they own. Hidden associated
values stay in the caller's frame-owned storage while the method is
suspended. A single method can also make synchronous operation calls
through another active handler, including handlers with captures.

When a loop drains a `darray[owned dyn Reader]` with `for reader in move readers`,
each iteration owns its current element. Cancellation also drops the unvisited
elements. The same cleanup applies to `for reader in rev(move readers)`.

### Separate compilation

A native Elisa caller can declare a separately compiled consumer with
`extern run(expert: dyn Expert[Count]) -> i32`. Both units must share the
protocol and associated type declarations. The consumer can call methods
and handle their declared errors without importing any implementation.
The compiler checks the package against the local extern signature,
including the order and identity of the associated types.

A consumer can also return ownership of one of its inputs. For example,
a separately compiled selector can expose this declaration.

```elisa
extern choose(first: owned dyn Reader, second: owned dyn Reader, select: bool) -> owned dyn Reader
```

Calling `choose(move first, move second, select)` transfers both packages.
The selector drops the unselected package. The caller owns the result and
must keep both possible backing frames alive until the result is dropped
or moved to another owner with the same lifetime constraint.

The linker cannot check whether the two units agree on that signature.
Use a shared declaration source and rebuild both units when the protocol
changes. Emit native library objects with `-emit obj`. A unit without
`main` retains entry points whose signatures carry protocol packages at
optimized levels such as `-O2`. The call requires `Unsafe.RawExtern`. The consumer must respect
the receiver's borrow lifetime. This representation is internal to the
native Elisa ABI.

## Span-like protocols

Parser and tree code can make custom span/range types participate in `left.span + right.span` by providing a visible `SpanLike` protocol impl.

```elisa
struct Span:
    start: i64
    end: i64

protocol SpanLike:
    type Range
    def combine(left: Range, right: Range) -> Range

impl SpanLike for Span:
    type Range = Span

    def combine(left: Span, right: Span) -> Span:
        return Span{start: left.start, end: right.end}

def binary_span(left: Span, right: Span) -> Span:
    return left + right
```

Current rules:

- `SpanLike` is a compile-time protocol, not a runtime trait object
- the `+` span algebra surface only applies to same-type, non-numeric operands
- if a visible `SpanLike` impl exists for that span type, `left + right` lowers to the impl's `combine(left, right)` method
- legacy helper lookup remains accepted as a compatibility path for older frontends
- the low-level explicit form remains available when desired: `Span.combine(left, right)` or `combine_span(left, right)`

## Generic call specialization

The preferred current generic-call surface is direct bracket specialization on the callee.

```elisa
value: int = identity[int](7)
```

Current rule:

- direct `fn[T](...)` is the only supported source spelling when the callee is named directly
- the older `.specialize[T]()` spelling has been removed; rewrite it to `fn[T]` or `fn[T](...)`

### Fresh type arguments

An unbound `fresh` in a function specialization introduces a nominal type
when the specialized function is called. Use it as a phantom parameter to connect a
resource to its handles without storing an identity field.

```elisa
struct Pool[Owner]:
    value: i32

struct Handle[Owner]:
    index: i32

def create[Owner](value: i32) -> Pool[Owner]:
    Pool[Owner]{value: value}

def issue[Owner](pool: Pool[Owner]) -> Handle[Owner]:
    Handle[Owner]{index: pool.value}

def read[Owner](pool: Pool[Owner], handle: Handle[Owner]) -> i32:
    pool.value + handle.index

def example() -> i32:
    left = create[fresh](20)
    right = create[fresh](1)
    token = issue(left)
    # read(right, token) would mix two distinct Owner types.
    read(left, token) + read(right, issue(right))
```

Uniform call syntax preserves the same owner constraints. For example,
`left.read(handle: left.issue())` is valid. A conditional combining
`left.issue()` and `right.issue()` has incompatible branch types.

A tuple can keep handles with different owners because each position has
its own type. Given `pair = (issue(left), issue(right))`, the call
`read(left, pair[0])` succeeds and `read(left, pair[1])` is rejected.
Destructuring the tuple or reading the handle from a generic record field
preserves that identity.

An inferred local can hold a factory with one fresh argument. Calls through a
copy of the factory follow the same rule as direct invocations.

```elisa
def use_factory() -> i32:
    factory = create[fresh]
    alias = factory
    first = factory(20)
    second = alias(1)
    # read(second, issue(first)) is rejected.
    read(first, issue(first)) + read(second, issue(second))
```

A comprehension cannot collect a fresh owner created in its body, or
handles that carry that owner. The collection would give different resources
one element type. Create the owner outside the comprehension to share it,
or return data independent of the owner from each iteration.

```elisa
    pool = create[fresh](1)
    handles = [issue(pool) for i in 0..<4]
    values = [create[fresh](i.i32()).value for i in 0..<4]
    # Rejected: pools = [create[fresh](i.i32()) for i in 0..<4]
```

The identity is static. Repeated execution of a call site does not create
a runtime generation counter or detect stale handles after reuse.
An existing visible type or type parameter named `fresh` takes precedence.

## Receiver-scoped extension impls

Receiver-scoped `impl Type:` blocks define extension methods.

```elisa
const enum Tok of i8:
    PLUS = 0

impl Tok:
    def score(self: Tok) -> i64:
        return 7

def read(tok: Tok) -> i64:
    return tok.score()
```

Current rules:

- `impl Type:` is the receiver-scoped extension form
- extension methods spell the receiver explicitly as the first parameter, usually `self: Type`
- method-call syntax like `tok.score()` is rewritten into an ordinary function call with the receiver inserted as argument zero
- named arguments, default arguments, and expression-block arguments still work after that receiver insertion and are reordered against the non-receiver parameters normally

Important precedence rule:

- if `obj.name` is already a real function-valued field access, `obj.name()` stays a field call and does not rewrite into an extension-method call

## UFCS over ordinary free functions

The compiler also supports UFCS-style rewriting for ordinary free functions whose first parameter is a value receiver.

```elisa
struct Box:
    value: i64

def scale(box: Box, delta: i64 = 1) -> i64:
    return box.value + delta

def read(box: Box) -> i64:
    return box.scale(5)
```

Current rules:

- if ordinary member lookup and extension-method lookup do not win first, the compiler may rewrite `value.func(args...)` into `func(value, args...)`
- this rewrite is based on the first parameter's type, so it is intentionally conservative rather than a broad “search anything named func” rule
- if the rewritten first parameter expects a compatible non-null ref, UFCS may autoref an addressable receiver into that ref parameter
- mutable ref receivers still require a writable receiver path, and broader coercions remain explicit
- ambiguity across candidates is rejected with a diagnostic that lists the visible candidate names

## Safe field and safe call chaining

Optional chaining works with fields, supported receiver-style calls, and argument-position transforms.

```elisa
struct Box:
    value: int

def read(maybe_box: Box?) -> int:
    _ = maybe_box?.value
    _ = maybe_box?.scale(2)
    return get maybe_box?.value else 0

def score(value: int) -> int:
    return value + 1

def read_transform(maybe_value: int?) -> int?:
    return maybe_value?.(score)
```

Current rules:

- `expr?.field` is the safe field form
- `expr?.call(...)` is the safe call form
- `expr?.(fn)` is the safe transform form, lowering to `fn(expr)` only when `expr` is present
- `expr?.(self.fn)` works with the same extension-method and UFCS rules as ordinary receiver calls; the unwrapped optional payload is placed into the argument slot selected by the rewritten call
- successful type propagation yields an optional result, for example `i64?`
- safe call and transform chaining only work when the underlying dispatch path is otherwise valid and follows the same conservative receiver-autoref rules as ordinary receiver calls

## Protocol value parameter shorthand

A function parameter `value: Painter` introduces an independently inferred type parameter constrained by `Painter`. It has the same static dispatch as `def draw[P: Painter](value: P)`. `P` names a type; `value` supplies the receiver instance. Reference and mutability qualifiers are preserved.

Each shorthand parameter is independent: `def combine(a: Painter, b: Painter)` permits two implementing types. An explicit shared type parameter, `def combine[P: Painter](a: P, b: P)`, requires the same type. Protocols remain constraints, rather than boxed runtime values, and cannot stand alone as concrete field or return types. Receiverless protocol methods remain valid for type-level operations.
