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

func TestQualifiedEffectCast(t *testing.T) {
	const source = `
module Requests:
    public:
        effect Input:
            def read() -> i64

        permission Access:
            includes Input

        def fetch() -> i64 can[Input]:
            Input.read()

handler static Fixed() for Requests::Input:
    def read() -> i64:
        resume(42)

def value() -> i64 can[Requests::Access]:
    can Requests::Input as Requests::Access:
        can Requests::Input with Fixed():
            return Requests::fetch()

@test
def qualified_cast() -> void:
    can Abort.Panic, Requests::Access:
        if value() != 42:
            panic("incorrect qualified handler result")
`
	runSingleTestProgramExpectOK(t, "qualified_cast", source, "qualified effect cast failed")
}
