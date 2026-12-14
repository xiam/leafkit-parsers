package sql

//go:generate sh ../tools/prosa.sh generate-go -in core.prosa -select Core -out core_gen.go -package sql -bindings core.bindings.json

import (
	"math"
	"strings"

	p "github.com/xiam/leafkit/parser"
	"github.com/xiam/leafkit/tree"
)

const (
	FileKind       tree.Kind = "sql:file"
	SelectKind     tree.Kind = "sql:select"
	IdentifierKind tree.Kind = "sql:identifier"
	NameKind       tree.Kind = "sql:name"
	StringKind     tree.Kind = "sql:string"
	NumberKind     tree.Kind = "sql:number"
	StarKind       tree.Kind = "sql:star"
	DistinctKind   tree.Kind = "sql:distinct"
	ProjectionKind tree.Kind = "sql:projection"
	TableKind      tree.Kind = "sql:table"
	JoinKind       tree.Kind = "sql:inner-join"
	ComparisonKind tree.Kind = "sql:comparison"
	OperatorKind   tree.Kind = "sql:operator"
	BinaryKind     tree.Kind = "sql:binary"
	GroupKind      tree.Kind = "sql:group"
	OrderKind      tree.Kind = "sql:order"
	DirectionKind  tree.Kind = "sql:direction"

	LogicalKind        tree.Kind = "sql:logical"
	PredicateGroupKind tree.Kind = "sql:predicate-group"
	NotKind            tree.Kind = "sql:not"
	NullTestKind       tree.Kind = "sql:null-test"
	ScalarSubqueryKind tree.Kind = "sql:scalar-subquery"
	DerivedTableKind   tree.Kind = "sql:derived-table"
	WithClauseKind     tree.Kind = "sql:with-clause"
	CTEKind            tree.Kind = "sql:cte"
	SetOperationKind   tree.Kind = "sql:set-operation"
	SetGroupKind       tree.Kind = "sql:set-group"
	SetDelimiterKind   tree.Kind = "sql:set-delimiter"
	SetModifierKind    tree.Kind = "sql:set-modifier"
)

func Token(kind p.TokenKind) p.Rule               { return p.Tok(p.Kind(kind)) }
func Skip(kind p.TokenKind) p.Rule                { return p.Drop(Token(kind)) }
func kw(word string) p.Rule                       { return Skip(Keyword(word)) }
func sym(text string) p.Rule                      { return Skip(Symbol(text)) }
func makeNode(kind tree.Kind, body p.Rule) p.Rule { return p.Make(string(kind), kind, body) }
func choose(rules ...p.Rule) p.Rule               { return p.Choose(p.ChoiceSpec{}, rules...) }

// recoverAt limits local recovery to a known lookahead. Its guard adds no
// expected tokens if the original failure occurred at unrelated input.
func recoverAt(slot string, body p.Rule, boundary p.Boundary) p.Rule {
	peek := p.Program("boundary", map[string]p.ProgramState{
		"boundary": {Step: func(look p.Look, _ p.View) p.Move {
			for _, pattern := range boundary.At {
				if p.Matches(look, pattern) {
					return p.Return()
				}
			}
			return p.Reject()
		}},
	})
	return choose(body, p.Seq(peek, p.Recover(slot, body, boundary)))
}

func statementEnd() p.Rule {
	return selectEnd(nil, false)
}

func selectEnd(setOperators []string, grouped bool) p.Rule {
	semi, eof := p.Kind(Symbol(";")), p.EndOfFile()
	return p.Program("end", map[string]p.ProgramState{
		"end": {Step: func(look p.Look, _ p.View) p.Move {
			if p.Matches(look, semi) || p.Matches(look, eof) ||
				(grouped && p.Matches(look, p.Kind(Symbol(")")))) {
				return p.Return()
			}
			for _, operator := range setOperators {
				if contextualName(look, operator) {
					return p.Return()
				}
			}
			// Preserve the parser's trailing-input diagnostic for a SELECT
			// prefix followed by unexpected input.
			return p.Reject(eof)
		}},
	})
}

// script keeps separators out of the tree. Only the repeating arm consumes
// separators, so an empty slot cannot stall the repetition.
func script(rule string) p.Rule {
	semi, eof := p.Kind(Symbol(";")), p.EndOfFile()
	boundary := p.Boundary{At: []p.Pattern{semi}}
	statement := p.Opt(p.Seq(
		p.Not(semi), p.Not(eof),
		p.Recover("file", p.Ref(rule), boundary),
		p.Recover("file", statementEnd(), boundary),
	))
	return p.Seq(statement, p.Many(p.Seq(sym(";"), statement)))
}

// Grammar returns independent rule maps. Replace named rules before Configure.
// All composition points retain parser.Ref calls: name, identifier, operand,
// expression, comparison, where, modifiers, projection, projection-only, table, join, order, select,
// and suffix. The empty suffix is the place for dialect LIMIT tails. The
// nested-suffix slot independently composes nested SELECT tails.
func Grammar() p.Grammar { return grammar(false, false, false, false, false, nil, false) }

// GrammarWithProjectionOnlySelect adds SELECT with a nonempty list of
// expression projections and optional AS aliases. The list must end the
// statement. FROM-bearing SELECTs keep the ordinary composition points.
func GrammarWithProjectionOnlySelect() p.Grammar {
	return grammar(true, false, false, false, false, nil, false)
}

// GrammarWithSelectArithmetic adds binary +, - and *, and explicit
// parentheses in projection expressions and comparison operands. It also
// enables projection-only SELECT. Other expression slots keep their grammar.
func GrammarWithSelectArithmetic() p.Grammar {
	return grammar(true, true, false, false, false, nil, false)
}

// GrammarWithCompoundWhere adds contextual NOT, scalar IS [NOT] NULL,
// predicate parentheses, AND and OR to WHERE over SELECT arithmetic. JOIN ON
// still uses the composable comparison rule.
func GrammarWithCompoundWhere() p.Grammar {
	return withCompoundWhere(GrammarWithSelectArithmetic())
}

// WithCompoundWhereAtom adds one dialect-owned predicate atom to an existing
// compound-WHERE grammar. The atom is tried after the shared comparison,
// grouped-predicate and NULL-test arms; JOIN ON continues to use the public
// comparison rule.
func WithCompoundWhereAtom(g p.Grammar, atom p.Rule) p.Grammar {
	return withCompoundWhere(g, atom)
}

// GrammarWithScalarSubqueries enables parenthesized SELECTs as whole
// projection expressions in addition to the compound WHERE grammar.
// The nested-select rule is the composition point for the SELECT inside
// parentheses. The select rule is the statement composition point.
// Both reuse the shared SELECT productions and lower-level rule references.
func GrammarWithScalarSubqueries() p.Grammar {
	return withCompoundWhere(grammar(true, true, true, false, false, nil, false))
}

// GrammarWithDerivedTables adds a parenthesized SELECT with a required AS
// alias to the initial FROM position, over the scalar subquery grammar.
func GrammarWithDerivedTables() p.Grammar {
	return withCompoundWhere(grammar(true, true, true, true, false, nil, false))
}

// GrammarWithCTEs adds a nonrecursive WITH clause to statement-level SELECT
// over the derived table grammar. Parenthesized SELECTs keep their existing rules.
func GrammarWithCTEs() p.Grammar {
	return withCompoundWhere(grammar(true, true, true, true, true, nil, false))
}

// GrammarWithUnion enables statement-level UNION, UNION ALL and UNION DISTINCT
// over the CTE grammar. Bare SELECT operands allow neither WITH nor query tails.
// The file rule calls statement, which recognizes compounds and calls select
// for standalone SELECTs. Replace statement to constrain either form, or select
// to constrain standalone SELECTs alone. Compound operands use the shared
// lower-level rules directly. For example, projection and table changes reach
// both forms, and nested-select governs SELECTs inside existing subqueries.
func GrammarWithUnion() p.Grammar {
	return withCompoundWhere(grammar(true, true, true, true, true, []string{"UNION"}, false))
}

// GrammarWithSetOperations extends GrammarWithUnion with INTERSECT and EXCEPT.
func GrammarWithSetOperations() p.Grammar {
	return withCompoundWhere(grammar(true, true, true, true, true, []string{"UNION", "INTERSECT", "EXCEPT"}, false))
}

// GrammarWithGroupedSetOperations adds parenthesized operands to set compounds.
func GrammarWithGroupedSetOperations() p.Grammar {
	return withCompoundWhere(grammar(true, true, true, true, true, []string{"UNION", "INTERSECT", "EXCEPT"}, true))
}

func contextualName(look p.Look, word string) bool {
	return p.Matches(look, p.Kind(NameToken)) && strings.EqualFold(look.Token.Text, word)
}

func contextualKeyword(word string) p.Rule {
	return p.Program(word, map[string]p.ProgramState{
		word: {Takes: []string{"done"}, Step: func(look p.Look, _ p.View) p.Move {
			if contextualName(look, word) {
				return p.Take("done", "")
			}
			return p.Reject()
		}},
		"done": {Control: func(p.View) p.Move { return p.Return() }},
	})
}

// ContextualKeyword matches a non-reserved word only at a grammar position
// where it has keyword meaning, preserving the same spelling as a name elsewhere.
func ContextualKeyword(word string) p.Rule { return contextualKeyword(word) }

func setStatement(operand p.Rule, operators []string, requireLink bool) p.Rule {
	boundary := p.Boundary{At: []p.Pattern{p.Kind(Symbol(";"))}}
	modifier := p.Opt(prosaSetModifier())
	links := make([]p.Rule, 0, len(operators))
	for _, operator := range operators {
		links = append(links, p.Seq(
			makeNode(OperatorKind, contextualKeyword(operator)),
			modifier,
			p.Recover(strings.ToLower(operator)+"-operand", operand, boundary),
		))
	}
	link := p.Bind("link", choose(links...))
	chain := p.Many(link)
	if requireLink {
		chain = p.Seq(link, chain)
	}
	return makeNode(SetOperationKind, p.Seq(p.Bind("left", operand), chain))
}

func withCompoundWhere(g p.Grammar, extra ...p.Rule) p.Grammar {
	group := prosaPredicateGroup()
	nullTest := prosaNullTest()
	parenthesizedNullTest := prosaParenthesizedNullTest()
	// Keep the public comparison composition slot as the comparison arm. NULL
	// has a fast non-parenthesized arm. Parenthesized NULL operands are tried
	// only after the predicate-group arm, so ordinary groups do not reparse
	// their arithmetic operand.
	atomRules := make([]p.Rule, 0, len(extra)+2)
	atomRules = append(atomRules, p.Ref("comparison"), nullTest)
	atomRules = append(atomRules, extra...)
	direct := p.Choose(p.ChoiceSpec{Lookahead: math.MaxInt}, atomRules...)
	groupedRules := make([]p.Rule, 0, len(extra)+3)
	groupedRules = append(groupedRules, p.Ref("comparison"), group, parenthesizedNullTest)
	groupedRules = append(groupedRules, extra...)
	grouped := p.Choose(p.ChoiceSpec{Lookahead: math.MaxInt}, groupedRules...)
	atom := p.Choose(p.ChoiceSpec{Lookahead: math.MaxInt}, p.Seq(p.Not(p.Kind(Symbol("("))), direct), grouped)
	g.Rules["not-atom"] = atom
	notProgram := p.Program("start", map[string]p.ProgramState{
		"start": {
			Takes: []string{"prefix"},
			Step: func(look p.Look, _ p.View) p.Move {
				if contextualName(look, "NOT") {
					return p.Take("prefix", "operator")
				}
				return p.Reject()
			},
		},
		"prefix": {
			Takes:     []string{"prefix"},
			Calls:     []string{"not-atom"},
			ReturnsTo: []string{"done"},
			Step: func(look p.Look, _ p.View) p.Move {
				if contextualName(look, "NOT") {
					return p.Take("prefix", "operator")
				}
				return p.Call("not-atom", "done", "operand")
			},
		},
		"done": {Control: func(p.View) p.Move { return p.Return() }},
	})
	g.Rules["not"] = p.Choose(p.ChoiceSpec{Lookahead: 2}, p.Make("not", NotKind, notProgram), atom)
	// Host-owned p.Expr boundary: binding an opaque host p.Ref("not") as a Prosa
	// expr atom fails statically at pinned Prosa e06255c ("expression atom must
	// consume at least one token"), and inlining it would break live dialect composition.
	g.Rules["where"] = p.Expr("where", p.Ref("not"),
		p.Operator{Form: p.Infix, Match: p.Kind(Keyword("OR")), Power: 1, Assoc: p.Left, Kind: LogicalKind},
		p.Operator{Form: p.Infix, Match: p.Kind(Keyword("AND")), Power: 2, Assoc: p.Left, Kind: LogicalKind},
	)
	return g
}

func grammar(projectionOnly, arithmetic, scalarSubqueries, derivedTables, ctes bool, setOperators []string, grouped bool) p.Grammar {
	ref := p.Ref
	selectValue := ref("expression")
	if arithmetic {
		selectValue = ref("arithmetic")
	}
	projectionValue := selectValue
	if scalarSubqueries {
		subquery := prosaScalarSubquery()
		// SELECT after the opening parenthesis distinguishes the scalar
		// subquery from the arithmetic group's prefix.
		projectionValue = p.Choose(p.ChoiceSpec{Lookahead: 2}, selectValue, subquery)
	}
	from := recoverAt("missing-table", ref("table"), p.Boundary{At: []p.Pattern{
		p.Kind(Keyword("WHERE")), p.Kind(Keyword("ORDER")), p.EndOfFile(),
	}})
	from = recoverAt("quoted-table", from, p.Boundary{
		At: []p.Pattern{p.Kind(UnterminatedNameToken)}, Consume: true,
	})
	if derivedTables {
		from = choose(from, prosaDerivedTable())
	}
	rightOperand := recoverAt("quoted-operand", selectValue, p.Boundary{
		At: []p.Pattern{p.Kind(UnterminatedStringToken), p.Kind(UnterminatedNameToken)}, Consume: true,
	})
	selectRule := prosaSelectStatement(from)
	if ctes {
		selectRule = prosaSelectWithCTE(from, statementEnd())
	} else if projectionOnly {
		selectRule = prosaSelectProjectionOnly(from, statementEnd())
	}
	rules := map[string]p.Rule{
		"file":            script("select"),
		"name":            prosaName(),
		"identifier":      prosaIdentifier(),
		"operand":         prosaOperand(),
		"expression":      ref("operand"),
		"modifiers":       prosaModifiers(),
		"projection-only": prosaProjectionOnly(projectionValue),
		"projection":      prosaProjection(projectionValue),
		"table":           prosaTable(),
		"comparison":      prosaComparison(selectValue, rightOperand),
		"where":           ref("comparison"),
		"join":            prosaJoin(),
		"order":           prosaOrder(),
		"suffix":          p.Seq(),
		"nested-suffix":   p.Seq(),
		"select":          selectRule,
	}
	if arithmetic {
		// Host-owned p.Expr boundary: binding an opaque host p.Ref("expression") as a
		// Prosa expr atom fails statically at pinned Prosa e06255c ("expression atom
		// must consume at least one token"), and inlining it would break live dialect
		// composition over the expression slot.
		rules["arithmetic"] = p.Expr("arithmetic", choose(ref("expression"), prosaGroup(selectValue)),
			p.Operator{Form: p.Infix, Match: p.Kind(Symbol("+")), Power: 1, Assoc: p.Left, Kind: BinaryKind},
			p.Operator{Form: p.Infix, Match: p.Kind(Symbol("-")), Power: 1, Assoc: p.Left, Kind: BinaryKind},
			p.Operator{Form: p.Infix, Match: p.Kind(Symbol("*")), Power: 2, Assoc: p.Left, Kind: BinaryKind},
		)
	}
	if scalarSubqueries {
		// The wrapper owns the closing delimiter and its span. The bare
		// inner SELECT only checks it as a projection-only terminator.
		rules["nested-select"] = prosaSelectNested(from)
	}
	if len(setOperators) > 0 {
		operand := prosaSelectSetOperand(from, selectEnd(setOperators, grouped))
		if grouped {
			operand = choose(operand, prosaSetGroup())
			rules["set-group-query"] = setStatement(operand, setOperators, false)
		}
		rules["statement"] = p.Choose(p.ChoiceSpec{Policy: p.Longest},
			setStatement(operand, setOperators, true), ref("select"))
		rules["file"] = script("statement")
	}
	return p.Grammar{Start: "file", Rules: rules}
}
