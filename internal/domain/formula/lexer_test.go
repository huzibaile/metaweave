package formula

import (
	"testing"
)

func TestLexerBasics(t *testing.T) {
	src := `price * quantity + if(discount > 0, discount, 0)`
	lex := NewLexer(src)
	expected := []TokenType{
		TokenIdent, TokenMul, TokenIdent, TokenPlus,
		TokenIdent, TokenLParen, TokenIdent, TokenGt,
		TokenNumber, TokenComma, TokenIdent, TokenComma,
		TokenNumber, TokenRParen, TokenEOF,
	}
	for i, exp := range expected {
		tok, err := lex.Next()
		if err != nil {
			t.Fatalf("token %d: %v", i, err)
		}
		if tok.Type != exp {
			t.Fatalf("token %d: expected %v, got %v (%q)", i, exp, tok.Type, tok.Value)
		}
	}
}

func TestLexerString(t *testing.T) {
	lex := NewLexer(`"hello \"world\""`)
	tok, err := lex.Next()
	if err != nil {
		t.Fatalf("lexer: %v", err)
	}
	if tok.Type != TokenString || tok.Value != `hello "world"` {
		t.Fatalf("unexpected token: %+v", tok)
	}
}
