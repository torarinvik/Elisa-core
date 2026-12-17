package main

import "testing"

func TestStaticHandlerInstallsHelperEffect(t *testing.T) {
	const source = `
effect Ask:
    def read() -> i64

handler static Constant(value: i64) for Ask:
    def read() -> i64:
        resume(value)

effect Query:
    def price() -> i64

module Prices:
    private:
        def leaf() -> i64 can[Ask]:
            Ask.read()

    public:
        handler static Local(value: i64) for Query:
            def price() -> i64:
                can Ask with Constant(value):
                    return leaf()

@test
def nested_helper() -> void:
    can Abort.Panic:
        can Query with Prices::Local(41):
            if Query.price() != 41:
                panic("lost the handler capture")
`
	runSingleTestProgramExpectOK(t, "nested_helper", source, "nested effect helper failed")
}

func TestStaticHandlerInstallsDirectEffect(t *testing.T) {
	const source = `
effect Trace:
    def record(value: i64) -> void

handler static Check(expected: i64) for Trace:
    def record(value: i64) -> void:
        can Abort.Panic:
            if value != expected:
                panic("incorrect nested capture")

effect Query:
    def run() -> void

handler static Local(expected: i64) for Query:
    def run() -> void:
        can Trace with Check(expected):
            Trace.record(17)

@test
def nested_direct() -> void:
    can Query with Local(17):
        Query.run()
`
	runSingleTestProgramExpectOK(t, "nested_direct", source, "nested direct effect failed")
}
