// 递归下降解析器：端口 of internal/domain/formula/parser.go。
// 优先级（低→高）：?:、||、&&、== !=、< <= > >=、+ -、* / %、一元 ! -、基本量。

import { Lexer, type Token, type TokenType } from './lexer'
import { INT64_MAX, INT64_MIN, ratFromString, type Rat } from './values'

export type AstNode =
  | { kind: 'literal'; value: LiteralValue }
  | { kind: 'field'; name: string }
  | { kind: 'unary'; op: '!' | '-'; expr: AstNode }
  | { kind: 'binary'; op: string; left: AstNode; right: AstNode }
  | { kind: 'call'; name: string; args: AstNode[] }
  | { kind: 'conditional'; cond: AstNode; then: AstNode; else: AstNode }

export type LiteralValue =
  | { kind: 'null' }
  | { kind: 'bool'; value: boolean }
  | { kind: 'int'; value: bigint }
  | { kind: 'decimal'; value: Rat }
  | { kind: 'string'; value: string }

const TYPE_NAMES: Record<TokenType, string> = {
  eof: 'EOF',
  number: 'number',
  string: 'string',
  bool: 'bool',
  null: 'null',
  ident: 'ident',
  dot: 'dot',
  lparen: 'lparen',
  rparen: 'rparen',
  comma: 'comma',
  plus: 'plus',
  minus: 'minus',
  mul: 'mul',
  div: 'div',
  mod: 'mod',
  eq: 'eq',
  ne: 'ne',
  lt: 'lt',
  le: 'le',
  gt: 'gt',
  ge: 'ge',
  and: 'and',
  or: 'or',
  not: 'not',
  question: 'question',
  colon: 'colon',
}

export class Parser {
  private readonly lex: Lexer
  private tok: Token = { type: 'eof', value: '', pos: 0 }

  constructor(src: string) {
    this.lex = new Lexer(src)
  }

  parse(): AstNode {
    this.advance()
    const node = this.parseExpr()
    if (this.tok.type !== 'eof') {
      throw new Error(`unexpected token "${this.tok.value}" at ${this.tok.pos}`)
    }
    return node
  }

  private advance(): void {
    this.tok = this.lex.next()
  }

  private expect(tt: TokenType): void {
    if (this.tok.type !== tt) {
      throw new Error(`expected ${TYPE_NAMES[tt]}, got "${this.tok.value}" at ${this.tok.pos}`)
    }
    this.advance()
  }

  private parseExpr(): AstNode {
    const node = this.parseOr()
    if (this.tok.type === 'question') {
      this.advance()
      const thenNode = this.parseExpr()
      this.expect('colon')
      const elseNode = this.parseExpr()
      return { kind: 'conditional', cond: node, then: thenNode, else: elseNode }
    }
    return node
  }

  private parseOr(): AstNode {
    let node = this.parseAnd()
    while (this.tok.type === 'or') {
      this.advance()
      const right = this.parseAnd()
      node = { kind: 'binary', op: '||', left: node, right }
    }
    return node
  }

  private parseAnd(): AstNode {
    let node = this.parseEquality()
    while (this.tok.type === 'and') {
      this.advance()
      const right = this.parseEquality()
      node = { kind: 'binary', op: '&&', left: node, right }
    }
    return node
  }

  private parseEquality(): AstNode {
    let node = this.parseComparison()
    while (this.tok.type === 'eq' || this.tok.type === 'ne') {
      const op = this.tok.value
      this.advance()
      const right = this.parseComparison()
      node = { kind: 'binary', op, left: node, right }
    }
    return node
  }

  private parseComparison(): AstNode {
    let node = this.parseAdditive()
    while (
      this.tok.type === 'lt' ||
      this.tok.type === 'le' ||
      this.tok.type === 'gt' ||
      this.tok.type === 'ge'
    ) {
      const op = this.tok.value
      this.advance()
      const right = this.parseAdditive()
      node = { kind: 'binary', op, left: node, right }
    }
    return node
  }

  private parseAdditive(): AstNode {
    let node = this.parseMultiplicative()
    while (this.tok.type === 'plus' || this.tok.type === 'minus') {
      const op = this.tok.value
      this.advance()
      const right = this.parseMultiplicative()
      node = { kind: 'binary', op, left: node, right }
    }
    return node
  }

  private parseMultiplicative(): AstNode {
    let node = this.parseUnary()
    while (this.tok.type === 'mul' || this.tok.type === 'div' || this.tok.type === 'mod') {
      const op = this.tok.value
      this.advance()
      const right = this.parseUnary()
      node = { kind: 'binary', op, left: node, right }
    }
    return node
  }

  private parseUnary(): AstNode {
    if (this.tok.type === 'not' || this.tok.type === 'minus') {
      const op = this.tok.value as '!' | '-'
      this.advance()
      const expr = this.parseUnary()
      return { kind: 'unary', op, expr }
    }
    return this.parsePrimary()
  }

  private parsePrimary(): AstNode {
    switch (this.tok.type) {
      case 'number':
        return this.parseNumber()
      case 'string': {
        const value = this.tok.value
        this.advance()
        return { kind: 'literal', value: { kind: 'string', value } }
      }
      case 'bool': {
        const value = this.tok.value === 'true'
        this.advance()
        return { kind: 'literal', value: { kind: 'bool', value } }
      }
      case 'null':
        this.advance()
        return { kind: 'literal', value: { kind: 'null' } }
      case 'ident':
        return this.parseIdentOrCall()
      case 'lparen': {
        this.advance()
        const node = this.parseExpr()
        this.expect('rparen')
        return node
      }
      default:
        throw new Error(`unexpected token "${this.tok.value}" at ${this.tok.pos}`)
    }
  }

  private parseNumber(): AstNode {
    const val = this.tok.value
    this.advance()
    if (/^\d+$/.test(val)) {
      const i = BigInt(val)
      if (i <= INT64_MAX && i >= INT64_MIN) {
        return { kind: 'literal', value: { kind: 'int', value: i } }
      }
    }
    const d = ratFromString(val)
    if (!d) throw new Error(`invalid number "${val}": syntax error`)
    return { kind: 'literal', value: { kind: 'decimal', value: d } }
  }

  /** 读取当前 token 类型。方法调用避免 TS 对 this.tok.type 的窄化在 advance() 后失效。 */
  private isType(tt: TokenType): boolean {
    return this.tok.type === tt
  }

  private parseIdentOrCall(): AstNode {
    const name = this.tok.value
    this.advance()

    // 字段引用：doc.field 或 field。根对象名被忽略（与后端一致）。
    if (this.isType('dot')) {
      this.advance()
      if (!this.isType('ident')) {
        throw new Error(`expected field name after '.' at ${this.tok.pos}`)
      }
      const field = this.tok.value
      this.advance()
      return { kind: 'field', name: field }
    }

    if (this.isType('lparen')) {
      this.advance()
      const args: AstNode[] = []
      if (!this.isType('rparen')) {
        for (;;) {
          args.push(this.parseExpr())
          if (!this.isType('comma')) break
          this.advance()
        }
      }
      this.expect('rparen')
      return { kind: 'call', name, args }
    }

    return { kind: 'field', name }
  }
}

/** 解析公式并返回 AST；语法错误以 Error 抛出。 */
export function parseFormula(src: string): AstNode {
  return new Parser(src).parse()
}
