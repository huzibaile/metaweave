// 词法分析：逐字符端口 of internal/domain/formula/lexer.go。
// 只接受 ASCII 标识符与数字（与后端按字节扫描的行为一致）。

export type TokenType =
  | 'eof'
  | 'number'
  | 'string'
  | 'bool'
  | 'null'
  | 'ident'
  | 'dot'
  | 'lparen'
  | 'rparen'
  | 'comma'
  | 'plus'
  | 'minus'
  | 'mul'
  | 'div'
  | 'mod'
  | 'eq'
  | 'ne'
  | 'lt'
  | 'le'
  | 'gt'
  | 'ge'
  | 'and'
  | 'or'
  | 'not'
  | 'question'
  | 'colon'

export interface Token {
  type: TokenType
  value: string
  pos: number
}

function isDigit(ch: string): boolean {
  return ch >= '0' && ch <= '9'
}

function isLetter(ch: string): boolean {
  return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z')
}

export class Lexer {
  private pos = 0
  constructor(private readonly src: string) {}

  next(): Token {
    this.skipWhitespace()
    if (this.pos >= this.src.length) {
      return { type: 'eof', value: '', pos: this.pos }
    }
    const ch = this.src[this.pos]
    const start = this.pos

    const simple: Record<string, TokenType> = {
      '.': 'dot',
      '(': 'lparen',
      ')': 'rparen',
      ',': 'comma',
      '+': 'plus',
      '*': 'mul',
      '/': 'div',
      '%': 'mod',
      '?': 'question',
      ':': 'colon',
      '-': 'minus',
    }
    if (ch in simple) {
      this.pos++
      return { type: simple[ch], value: ch, pos: start }
    }
    switch (ch) {
      case '=':
        this.pos++
        if (this.match('=')) return { type: 'eq', value: '==', pos: start }
        throw new Error(`unexpected '=' at ${start}`)
      case '!':
        this.pos++
        if (this.match('=')) return { type: 'ne', value: '!=', pos: start }
        return { type: 'not', value: '!', pos: start }
      case '<':
        this.pos++
        if (this.match('=')) return { type: 'le', value: '<=', pos: start }
        return { type: 'lt', value: '<', pos: start }
      case '>':
        this.pos++
        if (this.match('=')) return { type: 'ge', value: '>=', pos: start }
        return { type: 'gt', value: '>', pos: start }
      case '&':
        this.pos++
        if (this.match('&')) return { type: 'and', value: '&&', pos: start }
        throw new Error(`unexpected '&' at ${start}`)
      case '|':
        this.pos++
        if (this.match('|')) return { type: 'or', value: '||', pos: start }
        throw new Error(`unexpected '|' at ${start}`)
      case '"':
        return this.readString()
    }

    if (isDigit(ch)) return this.readNumber()
    if (isLetter(ch) || ch === '_') return this.readIdent()

    throw new Error(`unexpected character "${ch}" at ${start}`)
  }

  private skipWhitespace(): void {
    while (this.pos < this.src.length) {
      const ch = this.src[this.pos]
      if (ch === ' ' || ch === '\t' || ch === '\n' || ch === '\r' || ch === '\f' || ch === '\v') {
        this.pos++
      } else break
    }
  }

  private match(ch: string): boolean {
    if (this.pos < this.src.length && this.src[this.pos] === ch) {
      this.pos++
      return true
    }
    return false
  }

  private readString(): Token {
    const start = this.pos
    this.pos++ // opening quote
    let out = ''
    while (this.pos < this.src.length) {
      const ch = this.src[this.pos]
      if (ch === '"') {
        this.pos++
        return { type: 'string', value: out, pos: start }
      }
      if (ch === '\\' && this.pos + 1 < this.src.length) {
        const next = this.src[this.pos + 1]
        switch (next) {
          case 'n':
            out += '\n'
            break
          case 't':
            out += '\t'
            break
          case '\\':
          case '"':
            out += next
            break
          default:
            out += next
        }
        this.pos += 2
        continue
      }
      out += ch
      this.pos++
    }
    throw new Error(`unterminated string at ${start}`)
  }

  private readNumber(): Token {
    const start = this.pos
    while (this.pos < this.src.length && (isDigit(this.src[this.pos]) || this.src[this.pos] === '.')) {
      this.pos++
    }
    return { type: 'number', value: this.src.slice(start, this.pos), pos: start }
  }

  private readIdent(): Token {
    const start = this.pos
    while (this.pos < this.src.length) {
      const ch = this.src[this.pos]
      if (isLetter(ch) || isDigit(ch) || ch === '_') this.pos++
      else break
    }
    const value = this.src.slice(start, this.pos)
    let type: TokenType = 'ident'
    if (value === 'true' || value === 'false') type = 'bool'
    else if (value === 'null') type = 'null'
    return { type, value, pos: start }
  }
}
