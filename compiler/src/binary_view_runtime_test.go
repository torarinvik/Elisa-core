package main

import "testing"

func TestBinaryViewRoundTrip(t *testing.T) {
	const source = `
@fixed_layout
struct Pair:
    first: u16
    second: u16

def check(values: view[Pair]) -> i32:
    bytes = values.binary_bytes()
    restored: view[Pair] = get bytes.binary_view[Pair]() else return 1
    return 2 if restored.len != 2 or restored[1].second != 42
    return 3 if binary_view[Pair](bytes[0:3]) != null
    return 4 if binary_view[Pair](bytes[1:5]) != null
    empty: view[Pair] = get binary_view[Pair](bytes[1:1]) else return 5
    return 6 if empty.len != 0
    # Pair has alignment 2 and stride 4. A stride-alignment check would fail.
    middle: view[Pair] = get bytes[2:6].binary_view[Pair]() else return 7
    0 if middle[0].first == 2 and middle[0].second == 3 else 8

@fixed_layout
struct Block:
    words: u16[3]
    tag: u16

def check_block(values: view[Block]) -> i32:
    bytes = values.binary_bytes()
    restored: view[Block] = get bytes.binary_view[Block]() else return 1
    return 2 if bytes.len != 16 or restored.len != 2
    return 3 if restored[1].words[2] != 42
    0 if restored[0].tag == 7 else 4

@test
def binary_round_trip() -> void:
    blocks: Block[2] = [Block{words: [1, 2, 3], tag: 7}, Block{words: [4, 5, 42], tag: 8}]
    pairs: Pair[2] = [Pair{first: 1, second: 2}, Pair{first: 3, second: 42}]
    can Abort.Panic:
        if check(pairs[0:2]) != 0 or check_block(blocks[0:2]) != 0:
            panic("binary view failed")
`
	runSingleTestProgramExpectOK(t, "binary_round_trip", source, "binary view round trip failed")
}
