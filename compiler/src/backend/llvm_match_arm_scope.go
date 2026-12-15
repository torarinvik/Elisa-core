//go:build cgo

package backend

import "elisacore/src/backend/llvm"

// beginMatchArm opens the scope of one match arm. It comes before the arm's pattern
// test, because the test is what binds the pattern's names: a binder may shadow an
// outer local (docs/119 §2.2) and must neither outlive the arm nor reach a later one.
// The caller closes the scope with popScope once the arm is emitted.
func (s *functionState) beginMatchArm() {
	s.pushScope()
	s.scope.testingArmPattern = true
}

// enterMatchArmBody continues emission in the arm's body, where its pattern has matched.
func (s *functionState) enterMatchArmBody(bodyBB llvm.BlockRef) {
	s.scope.testingArmPattern = false
	llvm.PositionBuilderAtEnd(s.builder, bodyBB)
}

// patternBindingSlot finds storage that already exists for a pattern binder, so that
// every alternative of an or-pattern fills one slot. While an arm's pattern is being
// tested, only the arm itself can have declared such a slot. A binding of the same name
// further out is a different variable, which the pattern shadows and must not overwrite.
func (s *functionState) patternBindingSlot(name string) (valueBinding, bool) {
	if s.scope == nil || !s.scope.testingArmPattern {
		return s.lookupBinding(name)
	}
	if s.scope.bindingName == name {
		return s.scope.binding, true
	}
	binding, ok := s.scope.bindings[name]
	return binding, ok
}
