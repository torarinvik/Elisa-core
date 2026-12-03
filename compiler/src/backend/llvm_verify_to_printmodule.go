//go:build cgo

package backend

import (
	"fmt"
	"os"
	"strings"

	"elisacore/src/backend/llvm"
)

func (g *llvmGenerator) verify() error {
	if g.verifyObserver != nil {
		g.verifyObserver()
	}
	var message *llvm.Char
	status := llvm.VerifyModule(g.module, llvm.ReturnStatusAction, &message)
	if status == 0 {
		if message != nil {
			llvm.DisposeMessage(message)
		}
		return nil
	}
	errText := "LLVM module verification failed"
	if message != nil {
		errText = strings.TrimSpace(llvm.GoString(message))
		llvm.DisposeMessage(message)
	}
	if os.Getenv("ELISACORE_DUMP_MODULE_ON_VERIFY_FAILURE") == "1" {
		fmt.Fprintln(os.Stderr, g.printModule())
	}
	// The verifier message names IR values but no source location. Re-verify each
	// function to at least name the failing function(s) so the error can be traced
	// back to a source definition.
	var failing []string
	for fn := llvm.GetFirstFunction(g.module); fn != nil; fn = llvm.GetNextFunction(fn) {
		if llvm.CountBasicBlocks(fn) == 0 {
			continue
		}
		if llvm.VerifyFunction(fn, llvm.ReturnStatusAction) != 0 {
			var nameLen llvm.Size
			name := llvm.GoString(llvm.GetValueName2(fn, &nameLen))
			failing = append(failing, name)
		}
	}
	if len(failing) > 0 {
		errText = fmt.Sprintf("%s\nin function(s): %s", errText, strings.Join(failing, ", "))
	}
	return fmt.Errorf("%s", errText)
}
func (g *llvmGenerator) printModule() string {
	text := llvm.PrintModuleToString(g.module)
	defer llvm.DisposeMessage(text)
	return llvm.GoString(text)
}
