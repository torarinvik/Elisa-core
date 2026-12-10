//go:build cgo

package backend

import (
	"fmt"

	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/semantic"
)

// catchArmIncoming collects the value and block of every catch arm that reaches the
// catch's merge block.
type catchArmIncoming struct {
	values []llvm.ValueRef
	blocks []llvm.BlockRef
}

// catchArmsHaveGuard reports whether any error arm of a catch carries a guard. Such a
// catch tries its arms in order instead of switching once on the error tag, so a false
// guard can fall through to the next arm.
func catchArmsHaveGuard(arms []ast.CatchArm) bool {
	for _, arm := range arms {
		if arm.Guard != nil {
			return true
		}
	}
	return false
}

// emitGuardedCatchArms lowers the error arms of a catch as an ordered chain, starting
// in the current block. Each arm tests its tag (an error binding matches every error),
// binds its payload or error, and then tests its guard; a failed tag or guard moves on
// to the next arm. The chain ends in finalBB, which the checker proves unreachable:
// a total catch always ends in an unguarded arm covering what remains.
func (s *functionState) emitGuardedCatchArms(arms []ast.CatchArm, unionType *semantic.ErrorUnionType, errorValue, errorCode llvm.ValueRef, resultType semantic.Type, mergeBB, finalBB llvm.BlockRef, incoming *catchArmIncoming) error {
	for _, arm := range arms {
		nextBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("catch.next"))
		s.pushScope()
		err := s.emitGuardedCatchArm(arm, unionType, errorValue, errorCode, resultType, mergeBB, nextBB, incoming)
		s.popScope()
		if err != nil {
			return err
		}
		llvm.PositionBuilderAtEnd(s.builder, nextBB)
		if arm.ErrorBinding && arm.Guard == nil {
			break
		}
	}
	llvm.BuildBr(s.builder, finalBB)
	llvm.PositionBuilderAtEnd(s.builder, finalBB)
	llvm.BuildUnreachable(s.builder)
	return nil
}

// emitGuardedCatchArm emits one arm of the ordered chain in the current scope.
func (s *functionState) emitGuardedCatchArm(arm ast.CatchArm, unionType *semantic.ErrorUnionType, errorValue, errorCode llvm.ValueRef, resultType semantic.Type, mergeBB, nextBB llvm.BlockRef, incoming *catchArmIncoming) error {
	if arm.ErrorBinding {
		errorPtr, err := s.emitStackTempValue(errorValue, unionType.Errors, "catch.error")
		if err != nil {
			return err
		}
		s.defineBinding(arm.Name, valueBinding{ptr: errorPtr, typ: unionType.Errors, mutable: false})
	} else {
		matchedTag, ok := semantic.MatchCatchArmTag(unionType.Errors, arm.Name, s.currentNamespace())
		if !ok {
			return fmt.Errorf("catch arm %q does not match %s", arm.Name, semantic.ErrorSetDiagnosticName(unionType.Errors))
		}
		code, ok := unionType.Errors.TagCode(matchedTag)
		if !ok {
			return fmt.Errorf("missing error tag code for %s", matchedTag)
		}
		tagConst, err := s.errorCodeConstant(code)
		if err != nil {
			return err
		}
		armBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("catch.arm"))
		hit := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntEQ), errorCode, tagConst, cStringFree("catch.tag"))
		llvm.BuildCondBr(s.builder, hit, armBB, nextBB)
		llvm.PositionBuilderAtEnd(s.builder, armBB)
		if err := s.bindCatchArmPayload(arm, unionType, errorValue, matchedTag); err != nil {
			return err
		}
	}
	if err := s.emitMatchArmGuard(arm.Guard, nextBB); err != nil {
		return err
	}
	armValue, reachable, err := s.emitMatchExprArmBody(arm.Body, resultType)
	if err != nil {
		return err
	}
	if reachable && !s.currentBlockTerminated() {
		incoming.blocks = append(incoming.blocks, llvm.GetInsertBlock(s.builder))
		if !isVoidType(resultType) {
			incoming.values = append(incoming.values, armValue)
		}
		llvm.BuildBr(s.builder, mergeBB)
	}
	return nil
}

// bindCatchArmPayload binds the matched variant's payload (`E.Bad(x, y):`). The
// error-set value is a {code, flat-per-variant-payloads} struct; this variant's fields
// start at 1 plus the payload counts of all earlier variants.
func (s *functionState) bindCatchArmPayload(arm ast.CatchArm, unionType *semantic.ErrorUnionType, errorValue llvm.ValueRef, matchedTag string) error {
	if len(arm.Payload) == 0 || !unionType.Errors.HasPayloads() {
		return nil
	}
	base := 1
	for _, candidate := range unionType.Errors.Tags {
		if candidate == matchedTag {
			break
		}
		base += len(unionType.Errors.PayloadForTag(candidate))
	}
	fieldTypes := unionType.Errors.PayloadForTag(matchedTag)
	for i, binder := range arm.Payload {
		if binder == "_" || i >= len(fieldTypes) {
			continue
		}
		fieldVal := llvm.BuildExtractValue(s.builder, errorValue, llvm.Unsigned(base+i), cStringFree("catch.payload"))
		payloadPtr, err := s.emitStackTempValue(fieldVal, fieldTypes[i], "catch.payload")
		if err != nil {
			return err
		}
		s.defineBinding(binder, valueBinding{ptr: payloadPtr, typ: fieldTypes[i], mutable: false})
	}
	return nil
}
