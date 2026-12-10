package lexer

import "testing"

func TestDecimalSeparatorsStayBetweenDigits(t *testing.T) {
	tests := []struct {
		source string
		kind   TokenKind
		text   string
		tail   string
	}{
		{"1_000", TOKEN_INT_LIT, "1000", ""},
		{"1_000_000i64", TOKEN_INT_LIT, "1000000", ""},
		{"1_000.250_5", TOKEN_FLOAT_LIT, "1000.2505", ""},
		{"1e1_0", TOKEN_FLOAT_LIT, "1e10", ""},
		{"1_", TOKEN_INT_LIT, "1", "_"},
		{"1__0", TOKEN_INT_LIT, "1", "__0"},
		{"12", TOKEN_INT_LIT, "12", ""},
	}
	for _, tc := range tests {
		t.Run(tc.source, func(t *testing.T) {
			l := New("decimal.elisa", []byte(tc.source+"\n"))
			tokens := l.Tokenize()
			if errors := l.Errors(); len(errors) != 0 {
				t.Fatalf("lexer errors: %v", errors)
			}
			if len(tokens) < 2 || tokens[0].Kind != tc.kind || tokens[0].Text != tc.text {
				t.Fatalf("first token = %#v; want %v %q", tokens[0], tc.kind, tc.text)
			}
			if tc.tail == "" {
				if tokens[1].Kind != TOKEN_NEWLINE {
					t.Fatalf("unexpected token after literal: %#v", tokens[1])
				}
			} else if tokens[1].Kind != TOKEN_IDENT || tokens[1].Text != tc.tail {
				t.Fatalf("token after literal = %#v; want identifier %q", tokens[1], tc.tail)
			}
		})
	}
}
