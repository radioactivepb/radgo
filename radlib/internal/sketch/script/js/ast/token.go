package ast

// Token identifies a lexical token or operator.
type Token uint8

const (
	// Illegal is an invalid token. It is the zero value.
	Illegal Token = iota
	// EOF is the end of the input.
	EOF
	Identifier // includes contextual keywords such as let, async, of
	PrivateID  // #name
	Keyword    // reserved words; the parser looks at the text
	Number     // numeric literal
	BigInt     // bigint literal
	String     // string literal
	Template   // template head or no-substitution template; the parser rescans continuations
	RegExp     // set by rescanning a Div/DivAssign
	Punct      // unused marker

	LBrace   // {
	RBrace   // }
	LParen   // (
	RParen   // )
	LBracket // [
	RBracket // ]
	Dot      // .
	Ellipsis // ...
	Semi     // ;
	Comma    // ,
	Colon    // :
	Question // ?
	QDot     // ?.
	Arrow    // =>

	// Binary and unary operators.
	Lt        // <
	Gt        // >
	Le        // <=
	Ge        // >=
	Eq        // ==
	Ne        // !=
	StrictEq  // ===
	StrictNe  // !==
	Add       // +
	Sub       // -
	Mul       // *
	Div       // /
	Mod       // %
	Exp       // **
	Inc       // ++
	Dec       // --
	Shl       // <<
	Shr       // >>
	UShr      // >>>
	BitAnd    // &
	BitOr     // |
	BitXor    // ^
	Not       // !
	BitNot    // ~
	And       // &&
	Or        // ||
	Nullish   // ??
	Assign    // =
	AddAssign // +=
	// SubAssign is -=.
	SubAssign
	// MulAssign is *=.
	MulAssign
	// DivAssign is /=.
	DivAssign
	// ModAssign is %=.
	ModAssign
	// ExpAssign is **=.
	ExpAssign
	// ShlAssign is <<=.
	ShlAssign
	// ShrAssign is >>=.
	ShrAssign
	// UShrAssign is >>>=.
	UShrAssign
	// BitAndAssign is &=.
	BitAndAssign
	// BitOrAssign is |=.
	BitOrAssign
	// BitXorAssign is ^=.
	BitXorAssign
	AndAssign     // &&=
	OrAssign      // ||=
	NullishAssign // ??=
	At            // @

	// Keyword-like operators used in AST nodes.

	// Typeof is the typeof operator.
	Typeof
	// Void is the void operator.
	Void
	// Delete is the delete operator.
	Delete
	// In is the in operator.
	In
	// InstanceOf is the instanceof operator.
	InstanceOf
)

var tokNames = [...]string{
	Illegal: "illegal", EOF: "end of input", Identifier: "identifier", PrivateID: "private name",
	Keyword: "keyword", Number: "number", BigInt: "bigint", String: "string", Template: "template",
	RegExp: "regexp", LBrace: "{", RBrace: "}", LParen: "(", RParen: ")", LBracket: "[", RBracket: "]",
	Dot: ".", Ellipsis: "...", Semi: ";", Comma: ",", Colon: ":", Question: "?", QDot: "?.", Arrow: "=>",
	Lt: "<", Gt: ">", Le: "<=", Ge: ">=", Eq: "==", Ne: "!=", StrictEq: "===", StrictNe: "!==",
	Add: "+", Sub: "-", Mul: "*", Div: "/", Mod: "%", Exp: "**", Inc: "++", Dec: "--",
	Shl: "<<", Shr: ">>", UShr: ">>>", BitAnd: "&", BitOr: "|", BitXor: "^", Not: "!", BitNot: "~",
	And: "&&", Or: "||", Nullish: "??", Assign: "=", AddAssign: "+=", SubAssign: "-=", MulAssign: "*=",
	DivAssign: "/=", ModAssign: "%=", ExpAssign: "**=", ShlAssign: "<<=", ShrAssign: ">>=",
	UShrAssign: ">>>=", BitAndAssign: "&=", BitOrAssign: "|=", BitXorAssign: "^=", AndAssign: "&&=",
	OrAssign: "||=", NullishAssign: "??=", At: "@", Typeof: "typeof", Void: "void", Delete: "delete",
	In: "in", InstanceOf: "instanceof",
}

// String returns the Token as readable text.
func (t Token) String() string {
	if int(t) < len(tokNames) && tokNames[t] != "" {
		return tokNames[t]
	}
	return "token"
}

// IsAssign reports whether t is = or a compound assignment operator.
func (t Token) IsAssign() bool { return t >= Assign && t <= NullishAssign }

// BinaryOf returns the binary operator of a compound assignment, and
// Illegal for any other token.
func (t Token) BinaryOf() Token {
	switch t {
	case AddAssign:
		return Add
	case SubAssign:
		return Sub
	case MulAssign:
		return Mul
	case DivAssign:
		return Div
	case ModAssign:
		return Mod
	case ExpAssign:
		return Exp
	case ShlAssign:
		return Shl
	case ShrAssign:
		return Shr
	case UShrAssign:
		return UShr
	case BitAndAssign:
		return BitAnd
	case BitOrAssign:
		return BitOr
	case BitXorAssign:
		return BitXor
	case AndAssign:
		return And
	case OrAssign:
		return Or
	case NullishAssign:
		return Nullish
	}
	return Illegal
}
