//go:build cgo

package backend

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unsafe"

	"elisacore/src/backend/llvm"
	"elisacore/src/backend/llvmnative/resumableeffects"
)

func TestIndirectResumableCallRequiresCancellationGuard(t *testing.T) {
	const provider = `
@callback_table = constant [1 x ptr] [ptr @target.resumable]
declare ptr @target.resumable(ptr, i64, ptr) "elisa.resumable.entry"

@cleanups = global i64 0
declare i64 @checkpoint(i64) "elisa.effect"="suspend" "elisa.effect.operation"="1"
declare i1 @was_cancelled() "elisa.effect"="cancelled"

define i64 @target(i64 %argument) "elisa.effect"="resumable" {
  %reply = call i64 @checkpoint(i64 %argument), !elisa.cancellation.guarded !0
  %cancelled = call i1 @was_cancelled()
  br i1 %cancelled, label %cleanup, label %completed
cleanup:
  %count = load i64, ptr @cleanups
  %next = add i64 %count, 1
  store i64 %next, ptr @cleanups
  ret i64 0
completed:
  ret i64 %reply
}
!0 = !{}
`
	const client = `
@callback_table = external constant [1 x ptr]
@cleanups = external global i64

define i64 @invoke(i64 %argument) "elisa.effect"="resumable" {
entry:
  %callback = load ptr, ptr @callback_table
  %value = call i64 %callback(i64 %argument), !elisa.resumable.indirect !0
  ret i64 %value
}
define i64 @begin(i64 %argument) "elisa.effect"="begin" "elisa.effect.root"="invoke" {
  unreachable
}
define i64 @run(i64 %state) "elisa.effect"="run" {
  unreachable
}
define void @reply(i64 %state, i64 %value) "elisa.effect"="reply" {
  unreachable
}
define i64 @result(i64 %state) "elisa.effect"="result" "elisa.effect.begin"="begin" {
  unreachable
}
define void @cancel(i64 %state) "elisa.effect"="cancel" {
  unreachable
}

define i32 @main() {
  %state = call i64 @begin(i64 7)
  %operation = call i64 @run(i64 %state)
  %parked = icmp eq i64 %operation, 1
  br i1 %parked, label %resume, label %failure
resume:
  call void @reply(i64 %state, i64 42)
  %done = call i64 @run(i64 %state)
  %value = call i64 @result(i64 %state)
  %complete = icmp eq i64 %done, 0
  %answer = icmp eq i64 %value, 42
  %correct = and i1 %complete, %answer
  br i1 %correct, label %try_cancel, label %failure
try_cancel:
  %abandoned = call i64 @begin(i64 17)
  %pending = call i64 @run(i64 %abandoned)
  %waiting = icmp eq i64 %pending, 1
  br i1 %waiting, label %cancel_wait, label %failure
cancel_wait:
  call void @cancel(i64 %abandoned)
  %count = load i64, ptr @cleanups
  %once = icmp eq i64 %count, 1
  %status = select i1 %once, i32 0, i32 2
  ret i32 %status
failure:
  ret i32 1
}
!0 = !{}
`
	for _, guard := range []bool{false, true} {
		name := "unguarded"
		if guard {
			name = "guarded"
		}
		t.Run(name, func(t *testing.T) {
			generator, err := parseLLVMIRForSplitHalfTest(client)
			if err != nil {
				t.Fatal(err)
			}
			defer generator.dispose()
			symbol := llvm.CString("invoke")
			function := llvm.GetNamedFunction(generator.module, symbol)
			llvm.Free(unsafe.Pointer(symbol))
			calls := resumableeffects.SuspendingCalls(unsafe.Pointer(function))
			if len(calls) != 1 {
				t.Fatalf("found %d suspending calls, want one indirect call", len(calls))
			}
			if !guard {
				err := resumableeffects.Lower(unsafe.Pointer(generator.module))
				if err == nil || !strings.Contains(err.Error(), "indirect resumable call can be cancelled") {
					t.Fatalf("unguarded call was not refused: %v", err)
				}
				return
			}
			cancelled, _ := resumableeffects.GuardSuspension(calls[0])
			builder := llvm.CreateBuilderInContext(generator.context)
			defer llvm.DisposeBuilder(builder)
			llvm.PositionBuilderAtEnd(builder, llvm.BlockRef(cancelled))
			llvm.BuildRet(builder, llvm.ConstInt(llvm.Int64TypeInContext(generator.context), 0, 0))
			if remaining := resumableeffects.SuspendingCalls(unsafe.Pointer(function)); len(remaining) != 0 {
				t.Fatalf("guarded call was returned as unguarded: %v", remaining)
			}
			if err := resumableeffects.Lower(unsafe.Pointer(generator.module)); err != nil {
				t.Fatal(err)
			}
			ir := verifiedResumableIR(t, generator.module)
			providerModule, err := parseLLVMIRForSplitHalfTest(provider)
			if err != nil {
				t.Fatal(err)
			}
			defer providerModule.dispose()
			if err := resumableeffects.Lower(unsafe.Pointer(providerModule.module)); err != nil {
				t.Fatal(err)
			}
			providerIR := verifiedResumableIR(t, providerModule.module)
			if !strings.Contains(providerIR, "@callback_table = constant [1 x ptr] [ptr @target.resumable]") ||
				!strings.Contains(providerIR, "define ptr @target.resumable(") {
				t.Fatalf("method table did not retain its defined coroutine entry:\n%s", providerIR)
			}
			indirectEntry := regexp.MustCompile(`call ptr %[^ (,]+\(ptr %[^ ,]+, i64 %[^ ,]+, ptr %[^ )]+\)`)
			if !indirectEntry.MatchString(ir) {
				t.Fatalf("coroutine entry did not receive delimiter, operand and result storage:\n%s", ir)
			}
			clang, err := exec.LookPath("clang")
			if err != nil {
				t.Skip("clang not available for native execution")
			}
			dir := t.TempDir()
			input := filepath.Join(dir, "indirect.ll")
			if err := os.WriteFile(input, []byte(ir), 0600); err != nil {
				t.Fatal(err)
			}
			providerInput := filepath.Join(dir, "provider.ll")
			if err := os.WriteFile(providerInput, []byte(providerIR), 0600); err != nil {
				t.Fatal(err)
			}
			executable := filepath.Join(dir, "indirect")
			if output, err := exec.Command(clang, "-Wno-override-module", input, providerInput, "-o", executable).CombinedOutput(); err != nil {
				t.Fatalf("compile lowered coroutine: %v\n%s", err, output)
			}
			if output, err := exec.Command(executable).CombinedOutput(); err != nil {
				t.Fatalf("run indirect resumption and cancellation: %v\n%s", err, output)
			}
		})
	}
}

func verifiedResumableIR(t *testing.T, module llvm.ModuleRef) string {
	t.Helper()
	var message *llvm.Char
	status := llvm.VerifyModule(module, llvm.ReturnStatusAction, &message)
	if message != nil {
		defer llvm.DisposeMessage(message)
	}
	if status != 0 {
		t.Fatal(llvm.GoString(message))
	}
	text := llvm.PrintModuleToString(module)
	defer llvm.DisposeMessage(text)
	return llvm.GoString(text)
}
