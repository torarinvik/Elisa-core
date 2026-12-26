package semantic

import (
	"elisacore/src/ast"
	"fmt"
	"os"
	"strings"
)

// ELISA_STORE_PAYLOAD_TRACE=1 traces failed payload proofs; any other nonempty
// value filters by declaration-name prefix. Logging reads existing facts only.
var storePayloadTracePrefix = os.Getenv("ELISA_STORE_PAYLOAD_TRACE")

func (a *Analyzer) traceStorePayloadFailure(decl *ast.FuncDecl, other, index int, reason string, expr ast.Expr) {
	if storePayloadTracePrefix == "" {
		return
	}
	name, source, target, position := "<unknown>", "?", "?", "<unknown>"
	if decl != nil {
		name = decl.Name
		position = fmt.Sprint(decl.Pos())
		if other >= 0 && other < len(decl.Params) {
			source = decl.Params[other].Name
		}
		if index >= 0 && index < len(decl.Params) {
			target = decl.Params[index].Name
		}
	}
	if storePayloadTracePrefix != "1" && !strings.HasPrefix(name, storePayloadTracePrefix) {
		return
	}
	existingType := "<missing>"
	inner := storeScanUnwrap(expr)
	if expr != nil {
		position = fmt.Sprint(expr.Pos())
	}
	if t := a.exprType(inner); t != nil {
		existingType = typeString(t)
	}
	fmt.Fprintf(os.Stderr, "STOREPAYLOAD decl=%s source=%s[%d] target=%s[%d] reason=%s at=%s kind=%T existingType=%s\n", name, source, other+1, target, index+1, reason, position, inner, existingType)
}
