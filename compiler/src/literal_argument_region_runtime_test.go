package main

import "testing"

// A container literal passed straight to a function that grows it (`collect(5, [])`) is
// built in the caller's own region, which the call threads to the callee, exactly as for a
// named local. The returned container stays valid after the caller allocates more.
func TestLiteralArgumentToGrowerLivesInCallerRegion(t *testing.T) {
	src := `
def collect(count: i64, names: mutable darray[i64]) -> darray[i64]:
    can Memory.Allocate, Abort.Panic:
        for index in 0..<count:
            names.push(index * 3)
        names

def churn() -> i64:
    can Memory.Allocate, Abort.Panic:
        junk: mutable darray[i64] = []
        for i in 0..<4000 |junk|:
            junk.push(i.i64() * 7)
        return junk[3999]

@test
def bt() -> void:
    can Memory.Allocate, Memory.Release, Abort.Panic:
        found: darray[i64] = collect(50, [])
        seeded: darray[i64] = collect(3, [7])
        c: i64 = churn()
        if found.count != 50 or found[49] != 147 or c != 27993:
            panic("empty literal argument")
        if seeded.count != 4 or seeded[0] != 7 or seeded[3] != 6:
            panic("seeded literal argument")
`
	buildAndRunSoATest(t, "literal_argument_region", src, "bt")
}
