package formula

import (
	"fmt"
	"strings"
	"unicode"
)

// TokenType is the kind of lexical token.
type TokenType int

// Token types produced by the lexer.
const (
	TokenEOF TokenType = iota
	TokenNumber
	TokenString
	TokenBool
	TokenNull
	TokenIdent
	TokenDot
	TokenLParen
	TokenRParen
	TokenComma
	TokenPlus
	TokenMinus
	TokenMul
	TokenDiv
	TokenMod
	TokenEq
	TokenNe
	TokenLt
	TokenLe
	TokenGt
	TokenGe
	TokenAnd
	TokenOr
	TokenNot
	TokenQuestion
	TokenColon
)

// Token is a lexical token.
type Token struct {
	Type  TokenType
	Value string
	Pos   int
}

// Lexer tokenizes formula source.
type Lexer struct {
	src string
	pos int
}

// NewLexer creates a lexer for the source string.
func NewLexer(src string) *Lexer {
	return &Lexer{src: src}
}

// Next returns the next token.
func (l *Lexer) Next() (Token, error) {
	l.skipWhitespace()
	if l.pos >= len(l.src) {
		return Token{Type: TokenEOF, Pos: l.pos}, nil
	}

	ch := l.src[l.pos]
	start := l.pos

	switch ch {
	case '.':
		l.pos++
		return Token{Type: TokenDot, Value: ".", Pos: start}, nil
	case '(':
		l.pos++
		return Token{Type: TokenLParen, Value: "(", Pos: start}, nil
	case ')':
		l.pos++
		return Token{Type: TokenRParen, Value: ")", Pos: start}, nil
	case ',':
		l.pos++
		return Token{Type: TokenComma, Value: ",", Pos: start}, nil
	case '+':
		l.pos++
		return Token{Type: TokenPlus, Value: "+", Pos: start}, nil
	case '*':
		l.pos++
		return Token{Type: TokenMul, Value: "*", Pos: start}, nil
	case '/':
		l.pos++
		return Token{Type: TokenDiv, Value: "/", Pos: start}, nil
	case '%':
		l.pos++
		return Token{Type: TokenMod, Value: "%", Pos: start}, nil
	case '?':
		l.pos++
		return Token{Type: TokenQuestion, Value: "?", Pos: start}, nil
	case ':':
		l.pos++
		return Token{Type: TokenColon, Value: ":", Pos: start}, nil
	case '-':
		l.pos++
		return Token{Type: TokenMinus, Value: "-", Pos: start}, nil
	case '=':
		l.pos++
		if l.match('=') {
			return Token{Type: TokenEq, Value: "==", Pos: start}, nil
		}
		return Token{}, fmt.Errorf("unexpected '=' at %d", start)
	case '!':
		l.pos++
		if l.match('=') {
			return Token{Type: TokenNe, Value: "!=", Pos: start}, nil
		}
		return Token{Type: TokenNot, Value: "!", Pos: start}, nil
	case '<':
		l.pos++
		if l.match('=') {
			return Token{Type: TokenLe, Value: "<=", Pos: start}, nil
		}
		return Token{Type: TokenLt, Value: "<", Pos: start}, nil
	case '>':
		l.pos++
		if l.match('=') {
			return Token{Type: TokenGe, Value: ">=", Pos: start}, nil
		}
		return Token{Type: TokenGt, Value: ">", Pos: start}, nil
	case '&':
		l.pos++
		if l.match('&') {
			return Token{Type: TokenAnd, Value: "&&", Pos: start}, nil
		}
		return Token{}, fmt.Errorf("unexpected '&' at %d", start)
	case '|':
		l.pos++
		if l.match('|') {
			return Token{Type: TokenOr, Value: "||", Pos: start}, nil
		}
		return Token{}, fmt.Errorf("unexpected '|' at %d", start)
	case '"':
		return l.readString()
	}

	if unicode.IsDigit(rune(ch)) {
		return l.readNumber()
	}
	if unicode.IsLetter(rune(ch)) || ch == '_' {
		return l.readIdent()
	}

	return Token{}, fmt.Errorf("unexpected character %q at %d", ch, start)
}

func (l *Lexer) skipWhitespace() {
	for l.pos < len(l.src) {
		if unicode.IsSpace(rune(l.src[l.pos])) {
			l.pos++
		} else {
			break
		}
	}
}

func (l *Lexer) match(ch byte) bool {
	if l.pos < len(l.src) && l.src[l.pos] == ch {
		l.pos++
		return true
	}
	return false
}

func (l *Lexer) readString() (Token, error) {
	start := l.pos
	l.pos++ // opening quote
	var b strings.Builder
	for l.pos < len(l.src) {
		ch := l.src[l.pos]
		if ch == '"' {
			l.pos++
			return Token{Type: TokenString, Value: b.String(), Pos: start}, nil
		}
		if ch == '\\' && l.pos+1 < len(l.src) {
			next := l.src[l.pos+1]
			switch next {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			case '\\', '"':
				b.WriteByte(next)
			default:
				b.WriteByte(next)
			}
			l.pos += 2
			continue
		}
		b.WriteByte(ch)
		l.pos++
	}
	return Token{}, fmt.Errorf("unterminated string at %d", start)
}

func (l *Lexer) readNumber() (Token, error) {
	start := l.pos
	for l.pos < len(l.src) && (unicode.IsDigit(rune(l.src[l.pos])) || l.src[l.pos] == '.') {
		l.pos++
	}
	return Token{Type: TokenNumber, Value: l.src[start:l.pos], Pos: start}, nil
}

func (l *Lexer) readIdent() (Token, error) {
	start := l.pos
	for l.pos < len(l.src) && (unicode.IsLetter(rune(l.src[l.pos])) || unicode.IsDigit(rune(l.src[l.pos])) || l.src[l.pos] == '_') {
		l.pos++
	}
	value := l.src[start:l.pos]
	tok := Token{Type: TokenIdent, Value: value, Pos: start}
	switch value {
	case "true", "false":
		tok.Type = TokenBool
	case "null":
		tok.Type = TokenNull
	}
	return tok, nil
}
