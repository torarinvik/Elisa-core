package semantic

import "testing"

const optionalOwnerSource = `linear struct Token:
    id: i64

struct Box:
    slot: mutable Token?
    size: i64

enum Slot:
    Empty
    Full(token: Token)

def make(id: i64) -> Token:
    Token{id: id}

def spend(token: Token) -> i64:
    id = token.id
    _ = move token
    id

def maybe(flag: bool) -> Token?:
    return make(3) if flag
    null

def again(token: Token) -> Token:
    make(spend(move token) + 1)

def run(flag: bool) -> i64:
    `

// TestLinearValuesInOptionals checks that an optional owes the must-consume value it may hold
// on every path but those where it is known to be null, and that the value has one owner.
func TestLinearValuesInOptionals(t *testing.T) {
	const (
		dropped     = "must be consumed before scope exit"
		consumed    = `cannot be used: usage facts were consumed by argument to call "spend"`
		bound       = `"held" cannot be used: usage facts were consumed by bind to "token"`
		overwritten = `"held" must be consumed before it is overwritten`
		discarded   = "returned by this call must be consumed"
		repeated    = "is consumed on every iteration"
	)
	for name, test := range map[string]struct{ body, refusal string }{
		"and":             {"held: Token? = maybe(flag)\n    if held != null and flag:\n        return spend(move held)\n    0", dropped},
		"bind then move":  {"held: Token? = maybe(flag)\n    if held is token:\n        return spend(move token) + spend(move held)\n    0", bound},
		"bind twice":      {"held: Token? = maybe(flag)\n    total: mutable i64 = 0\n    if held is token:\n        total += spend(move token)\n    if held is again:\n        total += spend(move again)\n    total", bound},
		"bound dropped":   {"held: Token? = maybe(flag)\n    if held is token:\n        return 1\n    0", dropped},
		"box drop":        {"box: Box = Box{slot: make(1), size: 1}\n    box.size", dropped},
		"branch":          {"held: Token? = maybe(flag)\n    if flag:\n        if held is token:\n            return spend(move token)\n    0", dropped},
		"discarded":       {"maybe(flag)\n    0", discarded},
		"discarded plain": {"make(3)\n    0", discarded},
		"drop":            {"held: Token? = make(3)\n    0", dropped},
		"drop call":       {"held: Token? = maybe(flag)\n    0", dropped},
		"drop inferred":   {"held = maybe(flag)\n    0", dropped},
		"fill":            {"held: mutable Token? = null\n    held <- make(3)\n    0", dropped},
		"overwrite":       {"held: mutable Token? = make(3)\n    held <- null\n    0", overwritten},
		"plain overwrite": {"held: mutable Token = make(3)\n    held <- make(4)\n    spend(move held)", overwritten},
		"twice":           {"held: Token? = maybe(flag)\n    if held is token:\n        return spend(move token) + spend(move token)\n    0", consumed},
		"while stale":     {"held: mutable Token? = maybe(flag)\n    total: mutable i64 = 0\n    while held is token:\n        total += spend(move token)\n        break if total > 5\n    total", repeated},
		"both":            {"first: Token? = maybe(flag)\n    second: Token? = maybe(flag)\n    total: mutable i64 = 0\n    if first is token:\n        total += spend(move token)\n    if second is token:\n        total += spend(move token)\n    total", ""},
		"box null":        {"box: Box = Box{slot: null, size: 1}\n    box.size", ""},
		"box take":        {"box: Box = Box{slot: make(1), size: 1}\n    if box.slot is token:\n        return spend(move token)\n    0", ""},
		"discard":         {"held: Token? = maybe(flag)\n    _ = move held\n    0", ""},
		"early":           {"held: Token? = maybe(flag)\n    return 0 if held == null\n    spend(move held)", ""},
		"elif":            {"held: Token? = maybe(flag)\n    if held is token:\n        return spend(move token)\n    elif flag:\n        return 1\n    else:\n        return 2", ""},
		"else empty":      {"held: Token? = maybe(flag)\n    if held is token:\n        spend(move token)\n    else:\n        0", ""},
		"enum empty":      {"slot: Slot = Slot.Empty\n    0", ""},
		"eq null else":    {"held: Token? = maybe(flag)\n    if held == null:\n        0\n    else:\n        spend(move held)", ""},
		"fill consumed":   {"held: mutable Token? = null\n    held <- make(3)\n    _ = move held\n    0", ""},
		"get else":        {"token = get maybe(flag) else return 0\n    spend(move token)", ""},
		"is":              {"held: Token? = maybe(flag)\n    if held is token:\n        return spend(move token)\n    0", ""},
		"is call":         {"if maybe(flag) is token:\n        return spend(move token)\n    0", ""},
		"loop swap":       {"held: mutable Token = make(3)\n    for step in 0..<4 |held|:\n        held <- again(move held)\n    spend(move held)", ""},
		"nonnull":         {"held: Token? = maybe(flag)\n    if held != null:\n        return spend(move held)\n    0", ""},
		"null":            {"held: Token? = null\n    0", ""},
		"refill":          {"held: mutable Token? = make(3)\n    _ = move held\n    held <- null\n    0", ""},
		"swap":            {"held: mutable Token = make(3)\n    held <- again(move held)\n    spend(move held)", ""},
		"ternary":         {"held: Token? = maybe(flag)\n    spend(move held) if held != null else 0", ""},
		"uninit":          {"held: mutable Token\n    if flag:\n        held <- make(1)\n    else:\n        held <- make(2)\n    spend(move held)", ""},
		"uninit opt":      {"held: mutable Token?\n    held <- make(1)\n    _ = move held\n    0", ""},
		"while":           {"held: mutable Token? = maybe(flag)\n    total: mutable i64 = 0\n    while held is token:\n        total += spend(move token)\n        held <- null\n    total", ""},
		"while refill":    {"held: mutable Token? = maybe(flag)\n    total: mutable i64 = 0\n    while held is token:\n        total += spend(move token)\n        held <- maybe(total < 9)\n    total", ""},
	} {
		t.Run(name, func(t *testing.T) {
			checkLinearProgram(t, optionalOwnerSource+test.body+"\n", test.refusal)
		})
	}
}
