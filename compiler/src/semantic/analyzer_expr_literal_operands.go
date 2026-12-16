package semantic

import (
	"fmt"
	"strconv"

	"elisacore/src/ast"
	"elisacore/src/lexer"
)

// checkIntegerConstantFits refuses a compile-time integer that the place it is given to, of the
// type expected, cannot hold: `y: i8 = 1000` used to keep the low bits, -24. There is no cast, so
// the cut is unambiguously a bug; a cast that is written out still truncates.
func (a *Analyzer) checkIntegerConstantFits(expr ast.Expr, expected Type) {
	integer := heldIntegerType(expected)
	if spelled, fits := a.integerConstantFits(expr, integer); !fits {
		a.errorf(expr.Pos(), "integer literal %s does not fit in %s", spelled, integer)
	}
}

// heldIntegerType is the integer type a value given to expected is stored as, seen through an
// optional or an error union, or nil.
func heldIntegerType(expected Type) Type {
	switch t := expected.(type) {
	case *OptionalType:
		return heldIntegerType(t.Value)
	case *ErrorUnionType:
		return heldIntegerType(t.Value)
	}
	if expected == nil || !IsIntegralStorageType(expected) {
		return nil
	}
	return expected
}

// integerConstantFits reports whether expr, when it is a compile-time integer, fits in target,
// and how its value is spelled. Only targets under 64 bits are judged: a literal above the int64
// maximum stands for its bit pattern in a 64-bit type, so the fit test would be wrong there.
func (a *Analyzer) integerConstantFits(expr ast.Expr, target Type) (string, bool) {
	if target == nil {
		return "", true
	}
	if _, width, ok := BitIntInfo(target); !ok || width >= 64 {
		return "", true
	}
	if spelled, ok := literalPastInt64(expr); ok {
		return spelled, false
	}
	value, ok := a.evalConstExpr(expr)
	if !ok || value.Kind != ConstInt || IntegerTypeFitsValue(target, value.Int) {
		return "", true
	}
	return strconv.FormatInt(value.Int, 10), false
}

// literalPastInt64 spells the unsuffixed literal expr is, with its sign, where its magnitude is
// above the int64 maximum, so that no const value holds it.
func literalPastInt64(expr ast.Expr) (string, bool) {
	switch n := expr.(type) {
	case *ast.ParenExpr:
		return literalPastInt64(n.Inner)
	case *ast.UnaryExpr:
		if spelled, ok := literalPastInt64(n.Operand); ok && n.Op == lexer.TOKEN_MINUS {
			return "-" + spelled, true
		}
	case *ast.IntLit:
		if _, ok := ParseIntLiteral(n); ok || n.Suffix != "" {
			return "", false
		}
		base := 10
		if n.IsHex {
			base = 0
		}
		if value, err := strconv.ParseUint(n.Value, base, 64); err == nil {
			return fmt.Sprint(value), true
		}
	}
	return "", false
}

// checkBranchLiterals refuses the literals that the branches of expr give as its value where
// expected cannot hold them. The arms of a match and a recovery are analyzed without the type of
// their destination, so nothing else judges them.
func (a *Analyzer) checkBranchLiterals(expr ast.Expr, expected Type) {
	switch n := expr.(type) {
	case *ast.ParenExpr:
		a.checkBranchLiterals(n.Inner, expected)
	case *ast.TernaryExpr:
		a.checkBranchLiterals(n.Value, expected)
		a.checkBranchLiterals(n.Alt, expected)
	case *ast.MatchExpr:
		for _, arm := range n.Arms {
			a.checkBranchLiterals(matchArmTailExpr(arm.Body), expected)
		}
	case *ast.ExprBlock:
		a.checkBranchLiterals(n.Value, expected)
	default:
		if isLiteralArithmetic(expr) {
			a.checkIntegerConstantFits(expr, expected)
		}
	}
}

// checkLiteralOperand refuses an integer literal that the operation would cut to fit the typed
// operand beside it. `x + 5000000000` with `x: i32` computes in i32, so the literal takes that
// type just as it does in `x == 5000000000`, and used to be added as 705032704.
func (a *Analyzer) checkLiteralOperand(op lexer.TokenKind, literal ast.Expr, other Type) {
	if !isLiteralArithmetic(literal) {
		return
	}
	for paren, ok := literal.(*ast.ParenExpr); ok; paren, ok = literal.(*ast.ParenExpr) {
		literal = paren.Inner
	}
	operandType := valueContextOperandType(other)
	spelled, fits := a.integerConstantFits(literal, operandType)
	if fits || isBitwiseOperator(op) && a.fillsIntegerType(literal, operandType) {
		return
	}
	a.errorf(literal.Pos(), "integer literal %s does not fit in %s", spelled, operandType)
}

// fillsIntegerType reports whether the bits of the constant literal fit the width of target,
// whatever its sign. A bitwise operation works on the bits, so a mask that fills the width loses
// none of them: `flags & 0xFFFFFFFF` with `flags: i32`, or `bits ^ -1` with `bits: u32`.
func (a *Analyzer) fillsIntegerType(literal ast.Expr, target Type) bool {
	signed, width, ok := BitIntInfo(target)
	value, known := a.evalConstExpr(literal)
	return ok && known && IntegerTypeFitsValue(&BitIntType{Signed: !signed, Width: width}, value.Int)
}

// checkLiteralOperands checks the literal side of an arithmetic operation or comparison against
// the type of its other side. The count of a shift takes no type from the value it shifts, and a
// plain literal beside a comparison was judged when it was given the other side's type.
func (a *Analyzer) checkLiteralOperands(expr *ast.BinaryExpr, left, right Type) {
	comparison := isNumericComparisonOperator(expr.Op)
	if !comparison && !isArithmeticOperator(expr.Op) {
		return
	}
	literal, other := expr.Right, left
	if isLiteralArithmetic(expr.Left) {
		if isLiteralArithmetic(expr.Right) {
			return
		}
		literal, other = expr.Left, right
	} else if isShiftOperator(expr.Op) {
		return
	}
	if !comparison || !isUnsuffixedIntegerValueExpr(literal) {
		a.checkLiteralOperand(expr.Op, literal, other)
	}
}

// checkRangeLiterals checks a literal bound of a range against the type of the other bound, which
// is the type the range counts in.
func (a *Analyzer) checkRangeLiterals(start ast.Expr, startType Type, end ast.Expr, endType Type) {
	if isUnsuffixedIntegerValueExpr(end) && !isUnsuffixedIntegerValueExpr(start) {
		a.checkLiteralOperand(lexer.TOKEN_RANGE_LT, end, startType)
	} else if isUnsuffixedIntegerValueExpr(start) && !isUnsuffixedIntegerValueExpr(end) {
		a.checkLiteralOperand(lexer.TOKEN_RANGE_LT, start, endType)
	}
}

// isLiteralArithmetic reports whether expr is built from unsuffixed integer literals alone, so
// that the operand beside it decides its type.
func isLiteralArithmetic(expr ast.Expr) bool {
	switch n := expr.(type) {
	case *ast.ParenExpr:
		return isLiteralArithmetic(n.Inner)
	case *ast.UnaryExpr:
		return (n.Op == lexer.TOKEN_MINUS || n.Op == lexer.TOKEN_TILDE) && isLiteralArithmetic(n.Operand)
	case *ast.BinaryExpr:
		return isArithmeticOperator(n.Op) && isLiteralArithmetic(n.Left) && isLiteralArithmetic(n.Right)
	default:
		return isUnsuffixedIntegerValueExpr(expr)
	}
}

func isBitwiseOperator(op lexer.TokenKind) bool {
	return op == lexer.TOKEN_AMPERSAND || op == lexer.TOKEN_PIPE || op == lexer.TOKEN_CARET
}

func isShiftOperator(op lexer.TokenKind) bool {
	return op == lexer.TOKEN_LSHIFT || op == lexer.TOKEN_RSHIFT
}

func isArithmeticOperator(op lexer.TokenKind) bool {
	switch op {
	case lexer.TOKEN_PLUS, lexer.TOKEN_MINUS, lexer.TOKEN_STAR, lexer.TOKEN_SLASH, lexer.TOKEN_PERCENT:
		return true
	default:
		return isBitwiseOperator(op) || isShiftOperator(op)
	}
}
