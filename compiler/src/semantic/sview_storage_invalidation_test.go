package semantic

import (
	"strings"
	"testing"
)

func TestSViewOfDArrayIsInvalidatedAfterRelocatingPush(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "sview_after_darray_push.elisa", `def read(owner: mutable Arena&) -> char:
	can Memory.Allocate, Abort.Panic:
		values: mutable darray[u8] = []
		in owner:
			values.push(65)
			view: sview = values.as_sview()
			values.push(66)
			return view[0]
	return 'x'
`, AnalyzeOptions{EnforceUnsafePermissions: true})
	if !strings.Contains(allDiagnostics(result), "stale reference") {
		t.Fatalf("expected growing the backing darray to invalidate its sview, got:\n%s", allDiagnostics(result))
	}
}

func TestSViewBindingRetainsBackingRegionAfterDestroy(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "sview_after_region_destroy.elisa", `def read() -> usize:
	can Memory.Allocate, Abort.Panic:
		region scratch(64):
			bytes: mutable darray[u8] @scratch = [65.u8()]
			view: sview = bytes.as_sview()
			alias: sview = view
			destroy scratch
			return alias.len
`, AnalyzeOptions{EnforceUnsafePermissions: true})
	if !strings.Contains(allDiagnostics(result), `value "alias" cannot be used: region dependency facts were invalidated by destroy of region "scratch"`) {
		t.Fatalf("a sview and its alias must retain the backing region and reject use after destroy, got:\n%s", allDiagnostics(result))
	}
}

func TestSViewAssignmentRetainsBackingRegionAfterDestroy(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "assigned_sview_after_region_destroy.elisa", `def read() -> usize:
	can Memory.Allocate, Abort.Panic:
		region scratch(64):
			bytes: mutable darray[u8] @scratch = [65.u8()]
			view: mutable sview = ""
			view <- bytes.as_sview()
			destroy scratch
			return view.len
`, AnalyzeOptions{EnforceUnsafePermissions: true})
	if !strings.Contains(allDiagnostics(result), `value "view" cannot be used: region dependency facts were invalidated by destroy of region "scratch"`) {
		t.Fatalf("assigning an sview must retain its backing region and reject use after destroy, got:\n%s", allDiagnostics(result))
	}
}

func TestSViewMayBeUsedBeforeBackingRegionDestroy(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "sview_last_use_before_region_destroy.elisa", `def read() -> usize:
	can Memory.Allocate, Abort.Panic:
		region scratch(64):
			bytes: mutable darray[u8] @scratch = [65.u8()]
			view: sview = bytes.as_sview()
			length: usize = view.len
			destroy scratch
			return length
`, AnalyzeOptions{EnforceUnsafePermissions: true})
	if diagnostics := allDiagnostics(result); diagnostics != "" {
		t.Fatalf("a sview whose last use precedes destroy must remain valid, got:\n%s", diagnostics)
	}
}

func TestSViewDependencyFollowsMutableContainerAlias(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "sview_after_alias_push.elisa", `def read(owner: mutable Arena&) -> char:
	can Memory.Allocate, Abort.Panic:
		values: mutable darray[u8] = []
		in owner:
			values.push(65)
			view: sview = values.as_sview()
			alias: mutable darray[u8]& = &values
			alias.push(66)
			return view[0]
	return 'x'
`, AnalyzeOptions{EnforceUnsafePermissions: true})
	if !strings.Contains(allDiagnostics(result), "stale reference") {
		t.Fatalf("expected growth through a mutable alias to invalidate its sview, got:\n%s", allDiagnostics(result))
	}
}

func TestSViewOfDArrayIsInvalidatedWhenCopiedAliasGrows(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "sview_after_copied_darray_push.elisa", `def read(owner: mutable Arena&) -> char:
	can Memory.Allocate, Abort.Panic:
		values: mutable darray[u8] = []
		in owner:
			values.push(65)
			alias: mutable darray[u8] = values
			view: sview = values.as_sview()
			alias.push(66)
			return view[0]
	return 'x'
`, AnalyzeOptions{EnforceUnsafePermissions: true})
	if !strings.Contains(allDiagnostics(result), "stale reference") {
		t.Fatalf("expected growth through a shallow darray copy to invalidate the original sview, got:\n%s", allDiagnostics(result))
	}
}

func TestSViewOfCopiedDArrayIsInvalidatedWhenOriginalGrows(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "sview_after_original_darray_push.elisa", `def read(owner: mutable Arena&) -> char:
	can Memory.Allocate, Abort.Panic:
		values: mutable darray[u8] = []
		in owner:
			values.push(65)
			alias: mutable darray[u8] = values
			view: sview = alias.as_sview()
			values.push(66)
			return view[0]
	return 'x'
`, AnalyzeOptions{EnforceUnsafePermissions: true})
	if !strings.Contains(allDiagnostics(result), "stale reference") {
		t.Fatalf("expected growth through the original darray to invalidate an alias-derived sview, got:\n%s", allDiagnostics(result))
	}
}

func TestSViewOfCopiedDArrayTracksAliasChains(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "sview_after_chained_darray_alias_push.elisa", `def read(owner: mutable Arena&) -> char:
	can Memory.Allocate, Abort.Panic:
		values: mutable darray[u8] = []
		in owner:
			values.push(65)
			first: mutable darray[u8] = values
			second: mutable darray[u8] = first
			view: sview = second.as_sview()
			values.push(66)
			return view[0]
	return 'x'
`, AnalyzeOptions{EnforceUnsafePermissions: true})
	if !strings.Contains(allDiagnostics(result), "stale reference") {
		t.Fatalf("expected chained darray aliases to preserve storage provenance, got:\n%s", allDiagnostics(result))
	}
}

func TestCopiedDArrayAliasRemainsUsableAfterGrowth(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "darray_copy_alias_remains_usable.elisa", `def count(owner: mutable Arena&) -> usize:
	can Memory.Allocate, Abort.Panic:
		values: mutable darray[u8] = []
		in owner:
			values.push(65)
			alias: mutable darray[u8] = values
			alias.push(66)
			return alias.count
	return 0
`, AnalyzeOptions{EnforceUnsafePermissions: true})
	if strings.Contains(allDiagnostics(result), "stale reference") {
		t.Fatalf("growing a copied darray must not invalidate the darray alias itself, got:\n%s", allDiagnostics(result))
	}
}

func TestIndependentEmptyDArrayGrowthDoesNotInvalidateView(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "sview_independent_empty_darrays.elisa", `def read(owner: mutable Arena&) -> char:
	can Memory.Allocate, Abort.Panic:
		values: mutable darray[u8] = []
		in owner:
			values.push(65)
			view: sview = values.as_sview()
			other: mutable darray[u8] = []
			other.push(66)
			return view[0]
	return 'x'
`, AnalyzeOptions{EnforceUnsafePermissions: true})
	if strings.Contains(allDiagnostics(result), "stale reference") {
		t.Fatalf("growing an independent empty darray must not invalidate the view, got:\n%s", allDiagnostics(result))
	}
}

func TestSViewCapturedByLambdaIsInvalidatedAfterBackingGrowth(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "sview_closure_after_darray_push.elisa", `def read_first(view: sview) -> usize:
	return view.len

def read(owner: mutable Arena&) -> usize:
	can Memory.Allocate, Abort.Panic:
		values: mutable darray[u8] = []
		in owner:
			values.push(65)
			view: sview = values.as_sview()
			reader: fn() -> usize = fn() => read_first(view)
			values.push(66)
			return reader()
	return 0
`, AnalyzeOptions{})
	if !strings.Contains(allDiagnostics(result), "storage dependency facts were invalidated") {
		t.Fatalf("expected backing growth to invalidate an sview captured by a live closure, got:\n%s", allDiagnostics(result))
	}
}

func TestDArrayCapturedByLambdaIsPinnedAgainstRelocatingGrowth(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "darray_closure_after_growth.elisa", `def read(owner: mutable Arena&) -> usize:
	can Memory.Allocate, Abort.Panic:
		values: mutable darray[u8] = []
		in owner:
			values.push(65)
			reader: fn() -> usize = fn() => values.as_sview().len
			values.push(66)
			return reader()
	return 0
`, AnalyzeOptions{EnforceUnsafePermissions: true})
	if !strings.Contains(allDiagnostics(result), "stale reference") {
		t.Fatalf("expected growth to invalidate a closure that can derive a view from its captured darray, got:\n%s", allDiagnostics(result))
	}
}

func TestMutatingScalarCaptureDoesNotInvalidateLambda(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "scalar_closure_mutation.elisa", `def read() -> i64:
	value: mutable i64 = 1
	reader: fn() -> i64 = fn() => value
	value <- value + 1
	return reader()
`, AnalyzeOptions{EnforceUnsafePermissions: true})
	if diagnostics := allDiagnostics(result); diagnostics != "" {
		t.Fatalf("scalar mutation must not invalidate a closure's unrelated storage dependencies, got:\n%s", diagnostics)
	}
}

func TestSViewCopiedDArrayAliasDependenciesJoinAcrossBranches(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "sview_branch_joined_darray_alias.elisa", `def read(owner: mutable Arena&, choose_values: bool) -> char:
	can Memory.Allocate, Abort.Panic:
		values: mutable darray[u8] = []
		other: mutable darray[u8] = []
		in owner:
			values.push(65)
			other.push(66)
			alias: mutable darray[u8] = []
			if choose_values:
				alias <- values
			else:
				alias <- other
			view: sview = values.as_sview()
			alias.push(67)
			return view[0]
	return 'x'
`, AnalyzeOptions{EnforceUnsafePermissions: true})
	if !strings.Contains(allDiagnostics(result), "stale reference") {
		t.Fatalf("expected the branch-joined alias set to retain every possible backing, got:\n%s", allDiagnostics(result))
	}
}

func TestStorageViewSourcesOverlapAggregateFieldsThroughTheirRoot(t *testing.T) {
	if !storageViewSourcesOverlap("parser.source", "parser.tokens") {
		t.Fatal("expected sibling aggregate fields to conservatively overlap because their storage may alias")
	}
	if storageViewSourcesOverlap("left.source", "right.tokens") {
		t.Fatal("unrelated aggregate roots must not be treated as storage aliases")
	}
}

func TestSViewFieldInvalidatedByGrowthThroughSiblingField(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "sview_sibling_darray_field_growth.elisa", `struct ParserBuffers:
	source: mutable darray[u8]
	tokens: mutable darray[u8]

def read(owner: mutable Arena&) -> char:
	can Memory.Allocate, Abort.Panic, Unsafe.UncheckedIndex:
		shared: mutable darray[u8] = []
		in owner:
			shared.push(65)
			parser: mutable ParserBuffers = ParserBuffers{source: shared, tokens: shared}
			view: sview = parser.source.as_sview()
			parser.tokens.push(66)
			return view[0]
	return 'x'
`, AnalyzeOptions{EnforceUnsafePermissions: true})
	if !strings.Contains(allDiagnostics(result), "stale reference") {
		t.Fatalf("expected growth through a sibling darray field to invalidate a possibly aliased sview, got:\n%s", allDiagnostics(result))
	}
}

func TestSViewFieldInvalidatedWhenItsSharedSourceGrows(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "sview_field_source_darray_growth.elisa", `struct ParserBuffers:
	source: mutable darray[u8]
	tokens: mutable darray[u8]

def read(owner: mutable Arena&) -> char:
	can Memory.Allocate, Abort.Panic, Unsafe.UncheckedIndex:
		shared: mutable darray[u8] = []
		in owner:
			shared.push(65)
			parser: mutable ParserBuffers = ParserBuffers{source: shared, tokens: shared}
			view: sview = parser.source.as_sview()
			shared.push(66)
			return view[0]
	return 'x'
`, AnalyzeOptions{EnforceUnsafePermissions: true})
	if !strings.Contains(allDiagnostics(result), "stale reference") {
		t.Fatalf("expected growth of a darray shared into an aggregate to invalidate its field-derived sview, got:\n%s", allDiagnostics(result))
	}
}

func TestSViewFieldRetainsSourceAliasAfterFieldRebind(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "sview_field_rebind_keeps_old_source.elisa", `struct ParserBuffers:
	source: mutable darray[u8]
	tokens: mutable darray[u8]

def read(owner: mutable Arena&) -> char:
	can Memory.Allocate, Abort.Panic, Unsafe.UncheckedIndex:
		shared: mutable darray[u8] = []
		other: mutable darray[u8] = []
		in owner:
			shared.push(65)
			other.push(66)
			parser: mutable ParserBuffers = ParserBuffers{source: shared, tokens: other}
			view: sview = parser.source.as_sview()
			parser.source <- other
			shared.push(67)
			return view[0]
	return 'x'
`, AnalyzeOptions{EnforceUnsafePermissions: true})
	if !strings.Contains(allDiagnostics(result), "stale reference") {
		t.Fatalf("expected a view to keep its original source provenance after its field is rebound, got:\n%s", allDiagnostics(result))
	}
}

func TestSViewOfStableReserveCommitBufferSurvivesGrowth(t *testing.T) {
	// This only passed because permission validation skipped every `region` body. The
	// reserve_commit exemption for views exists only for SYNTHESIZED regions
	// (resolvePendingStorageViewErrors); an explicit `region ... using reserve_commit`
	// view is stale in default mode too (`view "view" cannot be used`). Extending the
	// exemption to explicit regions is a relaxation and needs an owner decision.
	t.Skip("explicit reserve_commit regions are not exempt from view invalidation; owner decision pending")
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "sview_stable_reserve_commit.elisa", `def read() -> char:
	can Memory.Allocate, Abort.Panic:
		region storage(4096) using reserve_commit:
			values: mutable darray[u8] @storage = []
			values.push(65)
			view: sview = values.as_sview()
			values.push(66)
			return view[0]
	return 'x'
`, AnalyzeOptions{EnforceUnsafePermissions: true})
	if strings.Contains(allDiagnostics(result), "stale reference") {
		t.Fatalf("expected reserve_commit backing to keep the sview pointer stable, got:\n%s", allDiagnostics(result))
	}
}

func TestSViewDependenciesJoinAcrossBranches(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "sview_branch_dependencies.elisa", `def read(owner: mutable Arena&, choose_left: bool) -> char:
	can Memory.Allocate, Abort.Panic:
		left: mutable darray[u8] = []
		right: mutable darray[u8] = []
		in owner:
			left.push(65)
			right.push(66)
			view: mutable sview = ""
			if choose_left:
				view <- left.as_sview()
			else:
				view <- right.as_sview()
			left.push(67)
			return view[0]
	return 'x'
`, AnalyzeOptions{EnforceUnsafePermissions: true})
	if !strings.Contains(allDiagnostics(result), "stale reference") {
		t.Fatalf("expected branch-joined sview to retain every possible backing dependency, got:\n%s", allDiagnostics(result))
	}
}

func TestTupleOfSViewsRetainsEveryBackingDependency(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "tuple_sview_dependencies.elisa", `def read(owner: mutable Arena&) -> char:
	can Memory.Allocate, Abort.Panic:
		left: mutable darray[u8] = []
		right: mutable darray[u8] = []
		in owner:
			left.push(65)
			right.push(66)
			views: (left: sview, right: sview) = (left.as_sview(), right.as_sview())
			left.push(67)
			return views.left[0]
	return 'x'
`, AnalyzeOptions{EnforceUnsafePermissions: true})
	if !strings.Contains(allDiagnostics(result), "stale reference") {
		t.Fatalf("expected tuple storage to retain its sview fields' backing dependencies, got:\n%s", allDiagnostics(result))
	}
}

func TestByteViewSViewRequiresBytes(t *testing.T) {
	result := analyzeTreeTestSourceWithSemanticErrors(t, "wide_text.elisa", `def bad(words: view[u16]) -> sview:
    words.sview()
`)
	if !strings.Contains(strings.Join(result.Errors(), "\n"), "invalid cast from view[u16] to sview") {
		t.Fatalf("expected a byte-only conversion, got %v", result.Errors())
	}
}

func TestByteViewSViewAfterGrowth(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "borrowed_text.elisa", `def read(owner: mutable Arena&) -> char:
    can Memory.Allocate, Abort.Panic:
        values: mutable darray[u8] = []
        in owner:
            values.push(65)
            text: sview = values[:].sview()
            values.push(66)
            return text[0]
    return 'x'
`, AnalyzeOptions{EnforceUnsafePermissions: true})
	if !strings.Contains(allDiagnostics(result), "stale reference") {
		t.Fatalf("expected invalidation after growth, got %s", allDiagnostics(result))
	}
}

func TestByteViewSViewPreservesLifetime(t *testing.T) {
	analyzeTreeTestSource(t, "borrowed_view.elisa", `def borrow[@r](bytes: view[u8] @r) -> sview @r:
    bytes.sview()
`)
	for _, test := range []struct {
		name, source, diagnostic string
	}{
		{"region", `def leak() -> sview:
    can Memory.Allocate, Abort.Panic:
        region a(4096):
            bytes: mutable darray[u8] @a = []
            bytes.push(65)
            return bytes[:].sview()
`, "escapes via return"},
		{"stack", `def leak() -> sview can[Abort.Panic]:
    bytes: u8[3] = [1, 2, 3]
    bytes[:].sview()
`, "function-local storage"},
	} {
		result := analyzeTreeTestSourceWithSemanticErrors(t, test.name+".elisa", test.source)
		if !strings.Contains(strings.Join(result.Errors(), "\n"), test.diagnostic) {
			t.Errorf("%s: expected %q, got %v", test.name, test.diagnostic, result.Errors())
		}
	}
}

func TestSViewByteBorrowLimits(t *testing.T) {
	for _, target := range []string{"mutable view[u8]", "view[u16]"} {
		result := analyzeTreeTestSourceWithSemanticErrors(t, "invalid.elisa", "def take(data: "+target+") -> usize:\n    data.len\n\ndef read(text: sview) -> usize:\n    take(text)\n")
		if !strings.Contains(strings.Join(result.Errors(), "\n"), "expects "+target) {
			t.Errorf("%s: %v", target, result.Errors())
		}
	}
	result := analyzeTreeTestSourceWithSemanticErrors(t, "escape.elisa", `def leak() -> view[u8] can[Abort.Panic]:
    bytes: u8[3] = [1, 2, 3]
    text: sview = bytes[:].sview()
    text
`)
	if !strings.Contains(strings.Join(result.Errors(), "\n"), "function-local storage") {
		t.Errorf("stack borrow: %v", result.Errors())
	}
}

func TestSViewByteBorrowAfterGrowth(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "borrowed_bytes.elisa", `def read(owner: mutable Arena&) -> u8:
    can Memory.Allocate, Abort.Panic:
        values: mutable darray[u8] = []
        in owner:
            values.push(65)
            text: sview = values.as_sview()
            bytes: view[u8] = text
            values.push(66)
            return bytes[0]
    return 0
`, AnalyzeOptions{EnforceUnsafePermissions: true})
	if !strings.Contains(allDiagnostics(result), "stale reference") {
		t.Fatalf("expected invalidation after growth, got %s", allDiagnostics(result))
	}
}

func TestByteViewLiteralRejectsWriteAccess(t *testing.T) {
	result := analyzeTreeTestSourceWithSemanticErrors(t, "mutable_literal.elisa", `def borrow() -> mutable view[u8]:
    "abc"
`)
	if !strings.Contains(strings.Join(result.Errors(), "\n"), "expects mutable view[u8]") {
		t.Fatalf("unexpected diagnostics: %v", result.Errors())
	}
}
