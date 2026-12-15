package semantic

import (
	"strings"
	"testing"
)

func TestAnalyzeStaticAssertAcceptsTrueConstant(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "static_assert_true.elisa", `def keep() -> void:
	static assert 5 > 3
`)
}

func TestAnalyzeTopLevelStaticAssertAcceptsTrueConstant(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "top_level_static_assert_true.elisa", `static assert 5 > 3

def keep() -> void:
	pass
`)
}

func TestAnalyzeStaticAssertBlockAcceptsTrueConstants(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "static_assert_block_true.elisa", `static assert:
	5 > 3
	8 > 4

def keep() -> void:
	static assert:
		true
		13 > 8
`)
}

func TestAnalyzeStaticAssertRejectsFalseConstant(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "static_assert_false.elisa", `def keep() -> void:
	static assert 5 < 3, "math broke"
`)
	if !strings.Contains(strings.Join(result.Errors(), "\n"), "static assert failed: math broke") {
		t.Fatalf("expected static assert failure diagnostic, got:\n%s", strings.Join(result.Errors(), "\n"))
	}
}

func TestAnalyzeStaticAssertBlockRejectsFalseConstant(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "static_assert_block_false.elisa", `static assert:
	5 > 3
	5 < 3, "block math broke"

def keep() -> void:
	pass
`)
	if !strings.Contains(strings.Join(result.Errors(), "\n"), "static assert failed: block math broke") {
		t.Fatalf("expected static assert block failure diagnostic, got:\n%s", strings.Join(result.Errors(), "\n"))
	}
}

func TestAnalyzeTopLevelStaticAssertRejectsFalseConstant(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "top_level_static_assert_false.elisa", `static assert 5 < 3, "math broke"

def keep() -> void:
	pass
`)
	if !strings.Contains(strings.Join(result.Errors(), "\n"), "static assert failed: math broke") {
		t.Fatalf("expected top-level static assert failure diagnostic, got:\n%s", strings.Join(result.Errors(), "\n"))
	}
}

func TestAnalyzeStaticAssertRequiresBoolCondition(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "static_assert_non_bool.elisa", `def keep() -> void:
	static assert 5
`)
	if !strings.Contains(strings.Join(result.Errors(), "\n"), "static assert condition must be bool") {
		t.Fatalf("expected static assert bool diagnostic, got:\n%s", strings.Join(result.Errors(), "\n"))
	}
}

func TestAnalyzeStaticBlockAcceptsStaticOnlyStatements(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "static_block_ok.elisa", `def keep() -> void:
	static:
		assert 5 > 3
		if true:
			assert 8 > 4
		else:
			assert false, "inactive"
		static:
			assert true
`)
}

func TestAnalyzeStaticBlockRejectsRuntimeStatements(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "static_block_runtime_stmt.elisa", `def keep() -> void:
	pass

def run() -> void:
	static:
		keep()
`)
	if !strings.Contains(strings.Join(result.Errors(), "\n"), "static expression statement must evaluate at compile time") {
		t.Fatalf("expected static-only block diagnostic, got:\n%s", strings.Join(result.Errors(), "\n"))
	}
}

func TestAnalyzeRejectsRuntimeCallToStaticFunction(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "static_def_runtime_call.elisa", `static def answer() -> i64:
	return 42

def keep() -> i64:
	return answer()
`)
	if !strings.Contains(strings.Join(result.Errors(), "\n"), `static function "answer" can only be called from a static context`) {
		t.Fatalf("expected static function runtime-call diagnostic, got:\n%s", strings.Join(result.Errors(), "\n"))
	}
}

func TestAnalyzeStaticAssertCanCallStaticFunction(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "static_def_static_assert.elisa", `static def answer(step: i64) -> i64:
	return step + 40

def keep() -> void:
	static assert answer(2) == 42
`)
}

func TestAnalyzeStaticExpressionStatementCanCallStaticFunction(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "static_def_static_stmt.elisa", `static def answer(step: i64) -> i64:
	return step + 40

def keep() -> void:
	static answer(2)
	static:
		answer(2)
`)
}

func TestAnalyzeStaticVoidFunctionMayFallThrough(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "static_def_void_fallthrough.elisa", `static def note() -> void:
	value: i64 = 42

def keep() -> void:
	static note()
	static:
		note()
`)
}

func TestAnalyzeStaticFunctionRejectsPanicAsReturnProof(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "static_def_panic_not_return_proof.elisa", `static def answer() -> i64:
	panic("boom")

def keep() -> void:
	pass
`)
	if !strings.Contains(strings.Join(result.Errors(), "\n"), `static function "answer" must return on all paths`) {
		t.Fatalf("expected static return diagnostic, got:\n%s", strings.Join(result.Errors(), "\n"))
	}
}

func TestAnalyzeStaticErrorCountsAsTerminatingBranch(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "static_def_static_error_terminates_branch.elisa", `static def answer(flag: bool) -> i64:
	if flag:
		return 42
	else:
		error("inactive")

def keep() -> void:
	static assert answer(true) == 42
`)
}

func TestAnalyzeStaticFunctionReportsActiveStaticError(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "static_def_reports_active_static_error.elisa", `static def answer() -> i64:
	error("boom")

def keep() -> void:
	static assert answer() == 42
`)
	errors := strings.Join(result.Errors(), "\n")
	if !strings.Contains(errors, `static error: boom`) {
		t.Fatalf("expected static error diagnostic, got:\n%s", errors)
	}
	if strings.Contains(errors, `must return on all paths`) {
		t.Fatalf("did not expect return-path diagnostic when static error terminates, got:\n%s", errors)
	}
}

func TestAnalyzeStaticFunctionCanUseLocalsAndCompileTimeIf(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "static_def_locals.elisa", `static def answer(step: i64) -> i64:
	value: mutable i64 = step + 40
	if value == 42:
		return value
	return 0

def keep() -> void:
	static assert answer(2) == 42
	static:
		local: i64 = answer(2)
		assert local == 42
`)
}

func TestAnalyzeStaticFunctionCanUseBoundedLoops(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "static_def_loops.elisa", `static def sum_to(limit: i64) -> i64:
	total: mutable i64 = 0
	for i in 0..<limit:
		total <- total + i
	while total < 10:
		total <- total + 1
	return total

def keep() -> void:
	static assert sum_to(4) == 10
`)
}

func TestAnalyzeStaticReflectionCanReadVariantsAndFields(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "static_reflection_variants_fields.elisa", `enum Maybe:
	None
	Some(value: i64)

struct Pair:
	left: i64
	right: bool

static def score() -> i64:
	variant_count: mutable i64 = 0
	payload_count: mutable i64 = 0
	for variant in variants(Maybe):
		variant_count <- variant_count + 1
		if variant.has_field("value"):
			payload_count <- payload_count + 1
	field_count: mutable i64 = 0
	for field in fields(Pair) where field.name != "right":
		field_count <- field_count + 1
	first_payload = variant.name for first variant in variants(Maybe) where variant.has_field("value")
	if (get first_payload else "") == "Some":
		return variant_count * 10 + payload_count * 5 + field_count + 1
	return 0

def keep() -> void:
	static assert variants(Maybe).count == 2
	static assert fields(Pair).count == 2
	static assert score() == 27
`)
}

func TestAnalyzeStaticReflectionFieldTypes(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "static_field_types.elisa", `struct Pair:
	left: i64
	right: bool

enum Item:
	Empty
	Value(weight: i32, enabled: bool)

def check() -> void:
	static assert fields(Pair)[0].type_name == "i64"
	static assert fields(Pair)[1].type_name == "bool"
	static assert variants(Item)[1].fields[0].type_name == "i32"
	static assert variants(Item)[1].fields[1].type_name == "bool"
`)
}

func TestAnalyzeStaticReflectionRejectsInvalidIndex(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "static_field_index.elisa", `struct One:
	value: i32

def check() -> void:
	static assert fields(One)[1].name == "value"
`)
	if !strings.Contains(strings.Join(result.Errors(), "\n"), "constant integer index in range 0..<1") {
		t.Fatalf("expected field index diagnostic, got %v", result.Errors())
	}
}

func TestAnalyzeStaticGenerateTypedAccessors(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "static_accessors.elisa", `struct Pair:
	left: i64
	right: bool

static generate:
	for field in fields(Pair):
		emit def read_${field.name}(pair: Pair) -> ${field.type_name}:
			return pair.${field.name}

def keep(pair: Pair) -> bool:
	return read_right(pair) and read_left(pair) > 0
`)
}

func TestAnalyzeStaticGenerateMakesDeclarationsVisible(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "static_generate_visible.elisa", `enum Expr:
	Int(value: i64)
	Bool(value: bool)

static generate:
	for variant in variants(Expr):
		emit def is_${variant.name}(expr: Expr) -> bool:
			return expr is Expr.${variant.name}

def keep(expr: Expr) -> bool:
	return is_Int(expr) or is_Bool(expr)
`)
}

// A non-constant interpolation is reported where it is written, so two of them in
// different modules are two diagnostics, each on its own source line.
func TestAnalyzeStaticGenerateInterpolationErrorsUseSourcePositions(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "static_generate_interp_positions.elisa", `enum Kind:
	One

module First:
	def runtime_name() -> i64:
		return 1
	static generate:
		for variant in variants(Kind):
			emit def first_${runtime_name()}() -> i64:
				return 0

module Second:
	def runtime_name() -> i64:
		return 1
	static generate:
		for variant in variants(Kind):
			emit def second_${runtime_name()}() -> i64:
				return 0
`)
	var lines []string
	for _, message := range result.Errors() {
		if strings.Contains(message, "static generate interpolation must evaluate at compile time") {
			lines = append(lines, message)
		}
	}
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "static_generate_interp_positions.elisa:9:") || !strings.HasPrefix(lines[1], "static_generate_interp_positions.elisa:17:") {
		t.Fatalf("expected one interpolation diagnostic on each emit line, got:\n%s", strings.Join(result.Errors(), "\n"))
	}
}

// An interpolation may call a static function, found nearest module first like any
// call: a nearer runtime function of the same name is the callee and is refused.
func TestAnalyzeStaticGenerateInterpolationCallsNearestStaticFunction(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "static_generate_interp_static_call.elisa", `enum Kind:
	One

module RuntimeParent:
	def local_build() -> i64:
		return 1
	module Child:
		static def local_build() -> i64:
			return 2
		static generate:
			for variant in variants(Kind):
				emit def generated_${local_build()}() -> i64:
					return 0

module StaticParent:
	static def local_build() -> i64:
		return 2
	module Child:
		def local_build() -> i64:
			return 1
		static generate:
			for variant in variants(Kind):
				emit def generated_${local_build()}() -> i64:
					return 0
`)
	var rows []string
	for _, message := range result.Errors() {
		if strings.Contains(message, "static generate interpolation must evaluate at compile time") {
			rows = append(rows, message)
		}
	}
	if len(rows) != 1 || !strings.HasPrefix(rows[0], "static_generate_interp_static_call.elisa:23:") {
		t.Fatalf("expected only the runtime-shadowed interpolation to be refused, got:\n%s", strings.Join(result.Errors(), "\n"))
	}
}

func TestAnalyzeStaticGenerateRejectsNonConstInterpolation(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "static_generate_bad_interp.elisa", `enum Expr:
	Int(value: i64)

def runtime_name() -> i64:
	return 1

static generate:
	emit def is_${runtime_name()}(expr: Expr) -> bool:
		return true
`)
	if !strings.Contains(strings.Join(result.Errors(), "\n"), "static generate interpolation must evaluate at compile time") {
		t.Fatalf("expected static generate interpolation diagnostic, got:\n%s", strings.Join(result.Errors(), "\n"))
	}
}

func TestAnalyzeStaticGenerateRejectsDuplicateGeneratedName(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "static_generate_duplicate.elisa", `enum Expr:
	Int(value: i64)

def is_Int(expr: Expr) -> bool:
	return false

static generate:
	for variant in variants(Expr):
		emit def is_${variant.name}(expr: Expr) -> bool:
			return expr is Expr.${variant.name}
`)
	if !strings.Contains(strings.Join(result.Errors(), "\n"), "duplicate declaration \"is_Int\"") {
		t.Fatalf("expected duplicate generated name diagnostic, got:\n%s", strings.Join(result.Errors(), "\n"))
	}
}

func TestAnalyzeStaticFunctionSupportsNamedAndDefaultArgs(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "static_def_named_defaults.elisa", `static def answer(step: i64, base: i64 = 40) -> i64:
	return base + step

def keep() -> void:
	static assert answer(step: 2) == 42
	static assert answer(base: 41, step: 1) == 42
`)
}

func TestAnalyzeStaticFunctionCanUseMatch(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "static_def_match.elisa", `const enum Op of i32:
	ADD = 1
	SUB = 2
	MUL = 3

static def classify(op: Op) -> i64:
	match op:
		Op.ADD | Op.SUB:
			return 1
		_:
			return 3

def keep() -> void:
	static assert classify(Op.ADD) == 1
	static assert classify(Op.SUB) == 1
	static assert classify(Op.MUL) == 3
`)
}

func TestAnalyzeStaticFunctionCanUseConstTuplesAndLists(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "static_def_const_aggregates.elisa", `static def score() -> i64:
	return (4, 9)[1] + ([3, 5, 7][2])

def keep() -> void:
	static assert score() == 16
`)
}

func TestAnalyzeStaticFunctionConstIndexFallback(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "static_def_const_index_fallback.elisa", `static def read_or_default() -> i64:
	items: i64[3] = [3, 5, 7]
	return get items[9] else 11

def keep() -> void:
	static assert read_or_default() == 11
`)
}

func TestAnalyzeStaticFunctionCanIndexConstAggregateLocals(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "static_def_const_aggregate_locals.elisa", `static def score() -> i64:
	pair = 4, 9
	items = [3, 5, 7]
	return pair[1] + items[2]

def keep() -> void:
	static assert score() == 16
`)
}

func TestAnalyzeStaticFunctionCanBuildDArrayWithPush(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "static_def_darray_push.elisa", `static def score() -> i64:
	items: mutable darray[i64] = []
	items.push(4)
	items.push(9)
	return items[0] + items[1]

def keep() -> void:
	static assert score() == 13
`)
}

func TestAnalyzeStaticFunctionDArrayPushUsesValueSemantics(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "static_def_darray_push_value_semantics.elisa", `static def score() -> i64:
	left: mutable darray[i64] = []
	left.push(4)
	right: mutable darray[i64] = left
	right.push(9)
	return left[0] + right[1]

def keep() -> void:
	static assert score() == 13
`)
}

func TestAnalyzeStaticFunctionCanBuildDArrayWithExtendAndCount(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "static_def_darray_extend_count.elisa", `static def score() -> i64:
	items: mutable darray[i64] = []
	chunk: i64[3] = [4, 9, 12]
	items.extend(chunk)
	return items.count + items[2]

def keep() -> void:
	static assert score() == 15
`)
}

func TestAnalyzeStaticFunctionCanUseConstQueries(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "static_def_const_queries.elisa", `static def score() -> i64:
	items: mutable darray[i64] = []
	chunk: i64[3] = [4, 9, 12]
	items.extend(chunk)
	assert any item in items where item == 9
	assert all item in items where item > 0
	assert (count item in items where item > 8) == 2
	selected = each item in items where item > 8
	assert selected.count == 2
	first_large = first item in items where item > 8
	missing = first item in items where item > 20
	return selected[0] + selected[1] + (get first_large else 0) + (get missing else 5)

def keep() -> void:
	static assert score() == 35
`)
}

func TestAnalyzeStaticFunctionCanUseTupleBinderConstQueries(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "static_def_tuple_query_binders.elisa", `static def score() -> i64:
	pairs = [(1, 4), (5, 3), (2, 9)]
	selected = each left, right in pairs where left < right
	assert selected.count == 2
	return selected[0][0] + selected[0][1] + selected[1][0] + selected[1][1]

def keep() -> void:
	static assert score() == 16
`)
}

func TestAnalyzeStaticFunctionCanUseTupleBinderIterLoops(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "static_def_tuple_iter_binders.elisa", `static def score() -> i64:
	pairs = [(1, 4), (5, 3), (2, 9)]
	total: mutable i64 = 0
	for left, right in pairs where left < right:
		total <- total + left + right
	return total

def keep() -> void:
	static assert score() == 16
`)
}

func TestAnalyzeStaticFunctionCanUsePatternFiltersInQueriesAndLoops(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "static_def_pattern_filters.elisa", `struct Pair:
	left: i64
	right: i64

static def score() -> i64:
	values = [Pair{left: 1, right: 4}, Pair{left: 5, right: 3}, Pair{left: 1, right: 2}]
	selected = each pair in values where pair is Pair{left: 1, right: value}
	total: mutable i64 = 0
	for pair in values where pair is Pair{left: 1, right: value}:
		total <- total + value
	return selected.count + total

def keep() -> void:
	static assert score() == 8
`)
}

func TestAnalyzeStaticFunctionCanUseListPatternFiltersInQueriesAndLoops(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "static_def_list_pattern_filters.elisa", `static def score() -> i64:
	values = [[1, 4], [5, 3], [1, 2]]
	selected = each pair in values where pair is [1, value]
	total: mutable i64 = 0
	for pair in values where pair is [1, value]:
		total <- total + value
	return selected.count + total

def keep() -> void:
	static assert score() == 8
`)
}

func TestAnalyzeStaticPatternFiltersSkipNonMatches(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "static_def_pattern_filters_skip_nonmatches.elisa", `struct Pair:
	left: i64
	right: i64

static def score() -> i64:
	records = [Pair{left: 1, right: 4}, Pair{left: 2, right: 8}]
	record_matches = each pair in records where pair is Pair{left: 9, right: value}
	lists = [[1, 4], [2, 8]]
	list_matches = each pair in lists where pair is [9, value]
	total: mutable i64 = 0
	for pair in records where pair is Pair{left: 9, right: value}:
		total <- total + value
	for pair in lists where pair is [9, value]:
		total <- total + value
	return record_matches.count + list_matches.count + total

def keep() -> void:
	static assert score() == 0
`)
}
