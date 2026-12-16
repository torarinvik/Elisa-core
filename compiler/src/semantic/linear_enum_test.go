package semantic

import "testing"

const enumOwnerSource = `linear struct Token:
    id: i64

enum Slot:
    Empty
    Full(token: Token)

enum Sized:
    None
    Some(token: Token, size: i64)

enum Pair:
    None
    Both(Token, Token)

def spend(token: Token) -> i64:
    id = token.id
    _ = move token
    id

def slot() -> Slot:
    Slot.Full(Token{id: 1})

def pair() -> Pair:
    Pair.Both(Token{id: 1}, Token{id: 2})

`

// TestLinearValuesInEnums checks that a variant's must-consume payloads are owed with or
// without a label, and that a match cannot lose one by leaving it unnamed.
func TestLinearValuesInEnums(t *testing.T) {
	const (
		dropped  = "must be consumed before scope exit"
		skipped  = "left unnamed by this match arm must be consumed; bind it to a name"
		consumed = `cannot be used: usage facts were consumed by argument to call "spend"`
	)
	for name, test := range map[string]struct{ body, refusal string }{
		"unlabelled drop":       {"def run(held: Pair) -> i64:\n    0", `"held._0" ` + dropped},
		"unlabelled skip":       {"def run(held: Pair) -> i64:\n    match held:\n        Pair.Both(first, _): spend(move first)\n        Pair.None: 0", `"held._1" ` + dropped},
		"unlabelled twice":      {"def run(held: Pair) -> i64:\n    match held:\n        Pair.Both(first, second): spend(move first) + spend(move first) + spend(move second)\n        Pair.None: 0", consumed},
		"unlabelled both":       {"def run(held: Pair) -> i64:\n    match held:\n        Pair.Both(first, second): spend(move first) + spend(move second)\n        Pair.None: 0", ""},
		"unlabelled none":       {"def run() -> i64:\n    held: Pair = Pair.None\n    0", ""},
		"unlabelled moved":      {"def run(held: Pair) -> Pair:\n    move held", ""},
		"call wildcard":         {"def run() -> i64:\n    match slot():\n        Slot.Empty: 0\n        _: 1", skipped},
		"call skip":             {"def run() -> i64:\n    match pair():\n        Pair.Both(first, _): spend(move first)\n        Pair.None: 0", skipped},
		"call statement":        {"def run() -> i64:\n    match slot():\n        Slot.Empty: return 0\n        _: return 1", skipped},
		"call taken":            {"def run() -> i64:\n    match slot():\n        Slot.Full(token): spend(move token)\n        _: 1", ""},
		"call taken statement":  {"def run() -> i64:\n    match slot():\n        Slot.Full(token): return spend(move token)\n        _: return 1", ""},
		"value wildcard":        {"def run(held: Slot) -> i64:\n    count = match held:\n        Slot.Empty: 0\n        _: 1\n    count", `"held.token" ` + dropped},
		"value skip":            {"def run(held: Slot) -> i64:\n    count = match held:\n        Slot.Empty: 0\n        Slot.Full(_): 1\n    count", `"held.token" ` + dropped},
		"value taken":           {"def run(held: Slot) -> i64:\n    count = match held:\n        Slot.Full(token): spend(move token)\n        _: 1\n    count", ""},
		"value kept":            {"def run(held: Slot) -> i64:\n    count = match held:\n        Slot.Full(token): 2\n        Slot.Empty: 0\n    count", `"token" ` + dropped},
		"value after":           {"def run(held: Slot) -> Slot:\n    count = match held:\n        Slot.Full(token): spend(move token)\n        Slot.Empty: 0\n    move held", "cannot be used"},
		"value guarded":         {"def run(held: Slot, flag: bool) -> i64:\n    count = match held:\n        Slot.Empty if flag: 0\n        Slot.Full(token): spend(move token)\n        _: 1\n    count", ""},
		"statement wildcard":    {"def run(held: Slot) -> i64:\n    total: mutable i64 = 0\n    match held:\n        Slot.Empty: total <- 1\n        _: total <- 2\n    total", `"held.token" ` + dropped},
		"statement taken":       {"def run(held: Slot) -> i64:\n    total: mutable i64 = 0\n    match held:\n        Slot.Full(token): total <- spend(move token)\n        _: total <- 2\n    total", ""},
		"statement refilled":    {"def run(given: Slot) -> i64:\n    held: mutable Slot = move given\n    total: mutable i64 = 0\n    match held:\n        Slot.Full(token): total <- spend(move token)\n        Slot.Empty: total <- 1\n    held <- slot()\n    _ = move held\n    total", ""},
		"literal then wildcard": {"def run(held: Sized) -> i64:\n    match held:\n        Sized.Some(token, 1): return spend(move token)\n        _: return 0", `"held.token" ` + dropped},
		"guard then wildcard":   {"def run(held: Slot, flag: bool) -> i64:\n    match held:\n        Slot.Full(token) if flag: return spend(move token)\n        _: return 0", `"held.token" ` + dropped},
		"named statement moved": {"def run(held: Slot) -> i64:\n    match held:\n        Slot.Full(token): return spend(move token)\n        _: return 1", ""},
	} {
		t.Run(name, func(t *testing.T) {
			checkLinearProgram(t, enumOwnerSource+test.body+"\n", test.refusal)
		})
	}
}
