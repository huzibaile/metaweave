package formula

import (
	"fmt"
	"strconv"

	"metaweave/internal/platform/decimal"
)

// Parser parses formula source into an AST.
type Parser struct {
	lex    *Lexer
	tok    Token
	hasTok bool
}

// NewParser creates a parser for the source.
func NewParser(src string) *Parser {
	return &Parser{lex: NewLexer(src)}
}

// Parse parses the source and returns the AST root.
func (p *Parser) Parse() (Node, error) {
	if err := p.advance(); err != nil {
		return nil, err
	}
	node, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	if p.tok.Type != TokenEOF {
		return nil, fmt.Errorf("unexpected token %q at %d", p.tok.Value, p.tok.Pos)
	}
	return node, nil
}

func (p *Parser) advance() error {
	tok, err := p.lex.Next()
	if err != nil {
		return err
	}
	p.tok = tok
	p.hasTok = true
	return nil
}

func (p *Parser) expect(tt TokenType) error {
	if p.tok.Type != tt {
		return fmt.Errorf("expected %v, got %q at %d", tt, p.tok.Value, p.tok.Pos)
	}
	return p.advance()
}

func (p *Parser) parseExpr() (Node, error) {
	node, err := p.parseOr()
	if err != nil {
		return nil, err
	}
	if p.tok.Type == TokenQuestion {
		if err := p.advance(); err != nil {
			return nil, err
		}
		thenNode, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		if err := p.expect(TokenColon); err != nil {
			return nil, err
		}
		elseNode, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		return Conditional{Cond: node, Then: thenNode, Else: elseNode}, nil
	}
	return node, nil
}

func (p *Parser) parseOr() (Node, error) {
	node, err := p.parseAnd()
	if err != nil {
		return nil, err
	}
	for p.tok.Type == TokenOr {
		if err := p.advance(); err != nil {
			return nil, err
		}
		right, err := p.parseAnd()
		if err != nil {
			return nil, err
		}
		node = BinaryOp{Op: "||", Left: node, Right: right}
	}
	return node, nil
}

func (p *Parser) parseAnd() (Node, error) {
	node, err := p.parseEquality()
	if err != nil {
		return nil, err
	}
	for p.tok.Type == TokenAnd {
		if err := p.advance(); err != nil {
			return nil, err
		}
		right, err := p.parseEquality()
		if err != nil {
			return nil, err
		}
		node = BinaryOp{Op: "&&", Left: node, Right: right}
	}
	return node, nil
}

func (p *Parser) parseEquality() (Node, error) {
	node, err := p.parseComparison()
	if err != nil {
		return nil, err
	}
	for p.tok.Type == TokenEq || p.tok.Type == TokenNe {
		op := p.tok.Value
		if err := p.advance(); err != nil {
			return nil, err
		}
		right, err := p.parseComparison()
		if err != nil {
			return nil, err
		}
		node = BinaryOp{Op: op, Left: node, Right: right}
	}
	return node, nil
}

func (p *Parser) parseComparison() (Node, error) {
	node, err := p.parseAdditive()
	if err != nil {
		return nil, err
	}
	for p.tok.Type == TokenLt || p.tok.Type == TokenLe || p.tok.Type == TokenGt || p.tok.Type == TokenGe {
		op := p.tok.Value
		if err := p.advance(); err != nil {
			return nil, err
		}
		right, err := p.parseAdditive()
		if err != nil {
			return nil, err
		}
		node = BinaryOp{Op: op, Left: node, Right: right}
	}
	return node, nil
}

func (p *Parser) parseAdditive() (Node, error) {
	node, err := p.parseMultiplicative()
	if err != nil {
		return nil, err
	}
	for p.tok.Type == TokenPlus || p.tok.Type == TokenMinus {
		op := p.tok.Value
		if err := p.advance(); err != nil {
			return nil, err
		}
		right, err := p.parseMultiplicative()
		if err != nil {
			return nil, err
		}
		node = BinaryOp{Op: op, Left: node, Right: right}
	}
	return node, nil
}

func (p *Parser) parseMultiplicative() (Node, error) {
	node, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	for p.tok.Type == TokenMul || p.tok.Type == TokenDiv || p.tok.Type == TokenMod {
		op := p.tok.Value
		if err := p.advance(); err != nil {
			return nil, err
		}
		right, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		node = BinaryOp{Op: op, Left: node, Right: right}
	}
	return node, nil
}

func (p *Parser) parseUnary() (Node, error) {
	if p.tok.Type == TokenNot || p.tok.Type == TokenMinus {
		op := p.tok.Value
		if err := p.advance(); err != nil {
			return nil, err
		}
		expr, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return UnaryOp{Op: op, Expr: expr}, nil
	}
	return p.parsePrimary()
}

func (p *Parser) parsePrimary() (Node, error) {
	switch p.tok.Type {
	case TokenNumber:
		return p.parseNumber()
	case TokenString:
		val := p.tok.Value
		if err := p.advance(); err != nil {
			return nil, err
		}
		return Literal{Value: StringValue(val)}, nil
	case TokenBool:
		val := p.tok.Value == "true"
		if err := p.advance(); err != nil {
			return nil, err
		}
		return Literal{Value: BoolValue(val)}, nil
	case TokenNull:
		if err := p.advance(); err != nil {
			return nil, err
		}
		return Literal{Value: Null}, nil
	case TokenIdent:
		return p.parseIdentOrCall()
	case TokenLParen:
		if err := p.advance(); err != nil {
			return nil, err
		}
		node, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		if err := p.expect(TokenRParen); err != nil {
			return nil, err
		}
		return node, nil
	default:
		return nil, fmt.Errorf("unexpected token %q at %d", p.tok.Value, p.tok.Pos)
	}
}

func (p *Parser) parseNumber() (Node, error) {
	val := p.tok.Value
	if err := p.advance(); err != nil {
		return nil, err
	}
	if i, err := strconv.ParseInt(val, 10, 64); err == nil {
		return Literal{Value: IntValue(i)}, nil
	}
	d, err := decimal.FromString(val)
	if err != nil {
		return nil, fmt.Errorf("invalid number %q: %w", val, err)
	}
	return Literal{Value: DecimalValue(d)}, nil
}

func (p *Parser) parseIdentOrCall() (Node, error) {
	name := p.tok.Value
	if err := p.advance(); err != nil {
		return nil, err
	}

	// Field reference: doc.field or just field
	if p.tok.Type == TokenDot {
		if err := p.advance(); err != nil {
			return nil, err
		}
		if p.tok.Type != TokenIdent {
			return nil, fmt.Errorf("expected field name after '.' at %d", p.tok.Pos)
		}
		field := p.tok.Value
		if err := p.advance(); err != nil {
			return nil, err
		}
		return FieldRef{Name: field}, nil
	}

	// Function call
	if p.tok.Type == TokenLParen {
		if err := p.advance(); err != nil {
			return nil, err
		}
		var args []Node
		if p.tok.Type != TokenRParen {
			for {
				arg, err := p.parseExpr()
				if err != nil {
					return nil, err
				}
				args = append(args, arg)
				if p.tok.Type != TokenComma {
					break
				}
				if err := p.advance(); err != nil {
					return nil, err
				}
			}
		}
		if err := p.expect(TokenRParen); err != nil {
			return nil, err
		}
		return Call{Name: name, Args: args}, nil
	}

	// Bare identifier as field reference
	return FieldRef{Name: name}, nil
}
