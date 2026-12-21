package semantic

import (
	"strings"
	"testing"
)

func TestStaticEffectHandlerLowersOperationToDirectCall(t *testing.T) {
	result := analyzeFunctionAnalysisTestSource(t, "static_effect_handler.elisa", `
effect Tick:
    def ping() -> void

handler Noop() for Tick:
    def ping() -> void:
        pass

def main() -> void:
    can Tick with Noop():
        Tick.ping()
`)
	mainSymbol, ok := result.GlobalScope.Lookup("main")
	if !ok {
		t.Fatal("expected main symbol")
	}
	mainType, ok := mainSymbol.Type.(*FuncType)
	if !ok {
		t.Fatalf("expected main function type, got %T", mainSymbol.Type)
	}
	if got := PermissionRefsString(mainType.PermissionRefs); got != "" {
		t.Fatalf("expected the local no-op handler to leave an empty residual row, got %q", got)
	}
	if _, ok := result.GlobalScope.Lookup(EffectHandlerMethodSymbolName("Noop", "ping")); !ok {
		t.Fatal("expected hidden direct handler operation symbol")
	}
	if strings.Contains(strings.Join(result.Errors(), "\n"), "requires an installed handler") {
		t.Fatal("a statically handled effect operation should not require a runtime handler")
	}
}

func TestAbstractEffectRequiresHandler(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "unhandled_effect.elisa", `
effect Tick:
    def ping() -> void

def main() -> void:
    Tick.ping()
`)
	if !strings.Contains(strings.Join(result.Errors(), "\n"), "requires an installed handler") {
		t.Fatalf("expected unhandled abstract effect diagnostic, got %v", result.Errors())
	}
}

func TestEffectViaKeepsAbstractAndConcretePermissions(t *testing.T) {
	result := analyzeFunctionAnalysisTestSource(t, "effect_via.elisa", `
effect Writer[T]:
    def write(value: T) -> void

permission MyConsole:
    Write

def use() -> void can[Writer[sview] via MyConsole.Write]:
    pass
`)
	sym, ok := result.GlobalScope.Lookup("use")
	if !ok {
		t.Fatal("expected use symbol")
	}
	fnType, ok := sym.Type.(*FuncType)
	if !ok {
		t.Fatalf("expected use function type, got %T", sym.Type)
	}
	got := PermissionRefsString(fnType.PermissionRefs)
	if !strings.Contains(got, "Writer[sview]") || !strings.Contains(got, "MyConsole.Write") {
		t.Fatalf("expected abstract effect and concrete realization to remain visible, got %q", got)
	}
}

func TestHandlerOperationCanGrantConcretePermission(t *testing.T) {
	result := analyzeFunctionAnalysisTestSource(t, "handler_concrete_permission.elisa", `
permission LocalConsole:
    Write

effect Writer[T]:
    def write(value: T) -> void

handler ConsoleLines(stream: i64) for Writer[sview]:
    def write(value: sview) -> void can[LocalConsole.Write]:
        can LocalConsole.Write:
            pass

def main() -> void can[Writer[sview] via LocalConsole.Write]:
    can Writer[sview] with ConsoleLines(1):
        Writer.write("hello")
`)
	if errors := result.Errors(); len(errors) != 0 {
		t.Fatalf("expected concrete permission to stay inside the handler realization, got %v", errors)
	}
	if _, ok := result.GlobalScope.Lookup(EffectHandlerMethodSymbolName("ConsoleLines", "write")); !ok {
		t.Fatal("expected handler operation to remain a direct hidden function")
	}
}

func TestZeroOverheadTailResumeIsInferredAndErased(t *testing.T) {
	result := analyzeFunctionAnalysisTestSource(t, "tail_resume.elisa", `
effect Tick:
    def ping() -> void

handler static Noop() for Tick:
    def ping() -> void:
        resume()

def main() -> void:
    can Tick with Noop:
        Tick.ping()
`)
	if errors := result.Errors(); len(errors) != 0 {
		t.Fatalf("expected tail resume to analyze cleanly, got %v", errors)
	}
	if _, ok := result.GlobalScope.Lookup(EffectHandlerMethodSymbolName("Noop", "ping")); !ok {
		t.Fatal("expected resumable operation to remain a direct hidden function")
	}
}

func TestZeroOverheadResumeRejectsNonTailShape(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "non_tail_resume.elisa", `
effect Tick:
    def ping() -> void

handler static Bad() for Tick:
    def ping() -> void:
        resume()
        return
`)
	if !strings.Contains(strings.Join(result.Errors(), "\n"), "must be exactly one final resume() statement") {
		t.Fatalf("expected non-tail resume diagnostic, got %v", result.Errors())
	}
}

func TestNestedStaticHandlersForwardMissingOperation(t *testing.T) {
	result := analyzeFunctionAnalysisTestSource(t, "nested_handler_forward.elisa", `
effect Tick:
    def ping() -> void
    def flush() -> void

handler Base() for Tick:
    def flush() -> void:
        pass

handler Inner() for Tick:
    def ping() -> void:
        pass

def main() -> void:
    can Tick with Base:
        can Tick with Inner:
            Tick.ping()
            Tick.flush()
`)
	if errors := result.Errors(); len(errors) != 0 {
		t.Fatalf("expected nested partial handlers to forward statically, got %v", errors)
	}
	for _, warning := range result.Warnings() {
		if strings.Contains(warning, "grants can[Tick] redundantly") {
			t.Fatalf("an inner handler changes operation resolution: %s", warning)
		}
	}
	if _, ok := result.GlobalScope.Lookup(EffectHandlerMethodSymbolName("Inner", "ping")); !ok {
		t.Fatal("expected inner direct operation symbol")
	}
	if _, ok := result.GlobalScope.Lookup(EffectHandlerMethodSymbolName("Base", "flush")); !ok {
		t.Fatal("expected enclosing direct operation symbol")
	}
}

func TestHandlerInstallationRequiresExactGenericSpecialization(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "handler_specialization_mismatch.elisa", `
effect Writer[T]:
    def write(value: T) -> void

handler TextSink() for Writer[sview]:
    def write(value: sview) -> void:
        pass

def main() -> void:
    can Writer[i64] with TextSink:
        Writer.write(1)
`)
	if !strings.Contains(strings.Join(result.Errors(), "\n"), "exact abstract effect specialization") {
		t.Fatalf("expected exact generic handler specialization diagnostic, got %v", result.Errors())
	}
}

func TestUnknownHandlerStillChecksCaptureExpressions(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "unknown_handler_capture.elisa", `
permission LocalPermission:
    Run

def main() -> void:
    can LocalPermission.Run with MissingHandler(unknown_capture):
        pass
`)
	diagnostics := strings.Join(result.Errors(), "\n")
	for _, required := range []string{`unknown effect handler "MissingHandler"`, `undefined identifier "unknown_capture"`} {
		if !strings.Contains(diagnostics, required) {
			t.Fatalf("missing %s in handler/capture diagnostics:\n%s", required, diagnostics)
		}
	}
}

func TestImmediateReply(t *testing.T) {
	const source = `
effect Ask:
    def get() -> i64

handler static Answer() for Ask:
    def get() -> i64:
        resume(40 + 2)

def main() -> i64:
    can Ask with Answer:
        return Ask.get()
`
	result := analyzeFunctionAnalysisTestSource(t, "reply.elisa", source)
	if errs := result.Errors(); len(errs) > 0 {
		t.Fatal(errs)
	}
	for _, bad := range []string{"resume(true)", "resume()", "resume(1, 2)", "resume(resume(1))", "resume(x: 1)", "resume(1)\n        resume(2)"} {
		t.Run(bad, func(t *testing.T) {
			invalid := strings.Replace(source, "resume(40 + 2)", bad, 1)
			result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "bad_reply.elisa", invalid)
			if len(result.Errors()) == 0 {
				t.Fatal("accepted invalid reply")
			}
		})
	}
}

func TestStaticHandlerGrantsFollowOnlyForwardedOperations(t *testing.T) {
	result := analyzeFunctionAnalysisTestSource(t, "inherited_handler.elisa", `
permission Output:
    Write

effect Writer:
    def write() -> void

handler Sink() for Writer:
    def write() -> void can[Output.Write]:
        can Output.Write:
            pass

def unrelated() -> void can[Output.Write]:
    can Output.Write:
        pass

def inner() -> void can[Writer]:
    Writer.write()
    unrelated()

def outer() -> void can[Writer]:
    inner()

def main() -> void:
    can Writer with Sink():
        outer()
`)
	warnings := strings.Join(result.Warnings(), "\n")
	if strings.Count(warnings, "no explicit local effect grant") != 1 || !strings.Contains(warnings, `call to "unrelated"`) {
		t.Fatalf("expected only the unrelated call to need a local grant, got:\n%s", warnings)
	}
}

func TestModuleEffectForwarding(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "module_effect_forwarding.elisa", `
struct Reply:
    unrelated: bool

module Queue:
    public:
        struct Ticket:
            number: u64

        struct Reply:
            accepted: bool

        effect Delivery:
            def accept(ticket: Ticket) -> Reply

        def report(ticket: Ticket) -> bool can Delivery:
            reply = Delivery.accept(ticket)
            reply.accepted

        def deliver(ticket: Ticket) -> bool can Delivery:
            report(ticket) can Delivery

handler static Receiver() for Queue::Delivery:
    def accept(ticket: Queue::Ticket) -> Queue::Reply:
        Queue::Reply{accepted: ticket.number == 1}

def main() -> i32:
    can Queue::Delivery with Receiver():
        return 0 if Queue::report(Queue::Ticket{number: 1}) else 1
`)
}

func TestLocalHandlerKeepsConcreteRequirements(t *testing.T) {
	result := analyzeFunctionAnalysisTestSource(t, "local_handler.elisa", `
permission Output:
    Write

effect Step:
    def proceed() -> void

handler static Continue() for Step:
    def proceed() -> void:
        pass

effect Send:
    def emit() -> void

handler static Sink() for Send:
    def emit() -> void can[Output.Write]:
        can Output.Write:
            pass

def controlled() -> void can[Step, Send]:
    Step.proceed()
    Send.emit()

def ordinary() -> void can[Send]:
    can Step with Continue():
        controlled()

def caller() -> void:
    can Send with Sink():
        ordinary()

def main() -> void:
    caller()
`)
	warnings := strings.Join(result.Warnings(), "\n")
	if strings.Count(warnings, "no explicit local effect grant") != 1 ||
		!strings.Contains(warnings, `call to "caller"`) || !strings.Contains(warnings, "add can Output.Write") {
		t.Fatalf("only the concrete output permission should escape the installations:\n%s", warnings)
	}
}

// A handler block answers the effect it installs, so a function that handles an effect
// inside itself is a plain function value. An effect the block does not install, and an
// effect that is only granted, still belong to the function's type.
func TestHandledEffectLeavesFunctionValueType(t *testing.T) {
	const prelude = `
effect Source:
    def at(index: usize) -> i64

effect Other:
    def read() -> i64

handler static Fixed() for Source:
    def at(index: usize) -> i64:
        7

def inner(index: usize) -> i64 can[Source]:
    Source.at(index)

def other() -> i64 can[Other]:
    Other.read()

def takes(next: fn() -> i64) -> i64:
    next()
`
	for _, tc := range []struct {
		name, body string
		failures   int
	}{
		{"handled_callee", `
def check() -> i64:
    can Source with Fixed():
        return inner(1)

def main() -> i64:
    takes(check)
`, 0},
		{"handled_operation", `
def check() -> i64:
    can Source with Fixed():
        return Source.at(1)

def main() -> i64:
    takes(check)
`, 0},
		{"other_effect_under_handler", `
def check() -> i64 can[Other]:
    can Source with Fixed():
        return inner(1) + other()

def main() -> i64 can[Other]:
    takes(check)
`, 1},
		{"granted_not_handled", `
def check() -> i64 can[Source]:
    can Source:
        return inner(1)

def main() -> i64 can[Source]:
    takes(check)
`, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			errs := analyzeContractStrict(t, tc.name+".elisa", prelude+tc.body).Errors()
			if len(errs) != tc.failures {
				t.Fatalf("want %d errors, got %d: %v", tc.failures, len(errs), errs)
			}
		})
	}
}
