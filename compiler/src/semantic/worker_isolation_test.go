package semantic

import (
	"elisacore/src/ast"
	"reflect"
	"testing"
)

func TestWorkerPrivateSpecializationSyntaxMaps(t *testing.T) {
	parent := &Analyzer{}
	root := reflect.ValueOf(parent).Elem()
	for _, path := range specializationASTMapPaths() {
		source := specializationField(root, path)
		source.Set(reflect.MakeMap(source.Type()))
	}
	worker := cloneAnalyzerValueForSpecialization(parent)
	for _, path := range specializationASTMapPaths() {
		source := specializationField(root, path)
		target := specializationField(worker, path)
		if source.Pointer() == target.Pointer() {
			t.Errorf("shared %s %s", analyzerStorageFieldName(path), source.Type())
		}
	}
}

func TestWorkerPrivateSolverHistory(t *testing.T) {
	parent := &Analyzer{}
	parent.smtHistoryFor = &ast.FuncDecl{}
	parent.smtHistory = make([]string, 1, 4)
	parent.smtHistory[0] = "parent"
	for _, clone := range []func(*Analyzer) reflect.Value{cloneAnalyzerValueForSpecialization, cloneAnalyzerValueForBodyWorker} {
		worker := clone(parent).Addr().Interface().(*Analyzer)
		if worker.smtHistoryFor != nil || len(worker.smtHistory) != 0 {
			t.Error("inherited solver history")
		}
		worker.currentFuncDecl = &ast.FuncDecl{}
		worker.noteSMTHistory("worker")
		if parent.smtHistory[0] != "parent" {
			t.Error("worker modified parent history")
		}
	}
}

func TestWorkerPrivateVisibility(t *testing.T) {
	original, local := &ast.FuncDecl{}, &ast.FuncDecl{}
	parent := &Analyzer{declVisibility: map[ast.Decl]string{original: "private"}}
	worker := cloneAnalyzerValueForSpecialization(parent).Addr().Interface().(*Analyzer)
	worker.parallel = &parallelWorkerState{specialization: &specializationContext{base: &Result{analyzer: parent}}}
	worker.declVisibility[local] = "public"
	if !worker.declIsPrivate(original, false) || worker.declIsPrivate(local, true) || !parent.declIsPrivate(local, true) {
		t.Fatal("specialization must inherit original visibility and isolate private syntax")
	}
}
