package main

import "testing"

// A plain value passed to a reference parameter whose region appears only in the referent's
// type (`index: Index[index_region]&`) is borrowed, as it is when another argument binds that
// region first. The callee grows the index through the borrow and the caller sees the growth.
func TestValueArgumentBorrowedWhenItBindsTheReferentRegion(t *testing.T) {
	src := `
struct Index[@r]:
    heads: mutable darray[usize] @r = []

def fill[@index_region](count: usize, index: mutable Index[index_region]&) -> void:
    can Memory.Allocate, Abort.Panic:
        for slot in 0..<count |index|:
            index.heads.push(slot * 2)

def total[@names_region, @index_region](names: darray[i64]& @names_region, index: Index[index_region]&) -> usize:
    names.count.usize() + index.heads[index.heads.count - 1]

@test
def bt() -> void:
    can Memory.Allocate, Memory.Release, Abort.Panic:
        region scratch:
            names: darray[i64] = [1, 2]
            index: mutable Index[scratch] = Index[scratch]{}
            fill(5, index)
            if index.heads.count != 5 or total(names, index) != 10:
                panic("borrowed index")
`
	buildAndRunSoATest(t, "referent_region_autoborrow", src, "bt")
}
