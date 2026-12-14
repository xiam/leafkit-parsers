package sql

import (
	"fmt"
	"strings"

	p "github.com/xiam/leafkit/parser"
	"github.com/xiam/leafkit/tree"
)

// ExtensionPrinter prints a dialect-owned node using recur for shared nodes.
// It must reject unsupported constructs rather than silently dropping them.
type ExtensionPrinter func(node tree.Node, recur func(tree.Node) (string, error)) (string, error)

// Print emits portable SQL for the core subset. It rejects diagnostics and
// dialect-only constructs. It emits ANSI quotes for decoded delimited values.
func Print(root tree.Node) (string, error) { return PrintWith(root, nil) }

// PrintWith keeps core printing shared while allowing dialect-owned nodes.
func PrintWith(root tree.Node, extension ExtensionPrinter) (string, error) {
	return printWith(root, extension, printOptions{})
}

// PrintWithProjectionOnlySelect also renders a SELECT whose from field is
// absent. Errors in a present from field are still reported.
func PrintWithProjectionOnlySelect(root tree.Node, extension ExtensionPrinter) (string, error) {
	return printWith(root, extension, printOptions{projectionOnly: true})
}

// PrintWithSelectArithmetic renders binary and grouped expressions as well
// as projection-only SELECTs.
func PrintWithSelectArithmetic(root tree.Node, extension ExtensionPrinter) (string, error) {
	return printWith(root, extension, printOptions{projectionOnly: true, arithmetic: true})
}

// PrintWithCompoundWhere also renders AND, OR and grouped WHERE predicates.
func PrintWithCompoundWhere(root tree.Node, extension ExtensionPrinter) (string, error) {
	return printWith(root, extension, printOptions{projectionOnly: true, arithmetic: true, compoundWhere: true})
}

// PrintWithScalarSubqueries also renders parenthesized SELECT projections.
func PrintWithScalarSubqueries(root tree.Node, extension ExtensionPrinter) (string, error) {
	return printWith(root, extension, printOptions{
		projectionOnly: true, arithmetic: true, compoundWhere: true, scalarSubqueries: true,
	})
}

// PrintWithDerivedTables also renders parenthesized FROM queries with explicit
// AS aliases, in addition to scalar projection subqueries.
func PrintWithDerivedTables(root tree.Node, extension ExtensionPrinter) (string, error) {
	return printWith(root, extension, printOptions{
		projectionOnly: true, arithmetic: true, compoundWhere: true, scalarSubqueries: true, derivedTables: true,
	})
}

// PrintWithCTEs also renders statement-level nonrecursive WITH clauses.
func PrintWithCTEs(root tree.Node, extension ExtensionPrinter) (string, error) {
	return printWith(root, extension, printOptions{
		projectionOnly: true, arithmetic: true, compoundWhere: true, scalarSubqueries: true, derivedTables: true, ctes: true,
	})
}

// PrintWithUnion also renders statement-level UNION and its explicit modifiers.
func PrintWithUnion(root tree.Node, extension ExtensionPrinter) (string, error) {
	return printWith(root, extension, printOptions{
		projectionOnly: true, arithmetic: true, compoundWhere: true, scalarSubqueries: true, derivedTables: true, ctes: true, union: true,
	})
}

// PrintWithSetOperations also renders INTERSECT and EXCEPT.
func PrintWithSetOperations(root tree.Node, extension ExtensionPrinter) (string, error) {
	return printWith(root, extension, printOptions{
		projectionOnly: true, arithmetic: true, compoundWhere: true, scalarSubqueries: true, derivedTables: true, ctes: true, union: true, setOperations: true,
	})
}

// PrintWithGroupedSetOperations also renders explicitly parenthesized operands.
func PrintWithGroupedSetOperations(root tree.Node, extension ExtensionPrinter) (string, error) {
	return printWith(root, extension, printOptions{
		projectionOnly: true, arithmetic: true, compoundWhere: true, scalarSubqueries: true, derivedTables: true, ctes: true, union: true, setOperations: true, groupedSets: true,
	})
}

type printOptions struct {
	projectionOnly   bool
	arithmetic       bool
	compoundWhere    bool
	scalarSubqueries bool
	derivedTables    bool
	ctes             bool
	union            bool
	setOperations    bool
	groupedSets      bool
}

func printWith(root tree.Node, extension ExtensionPrinter, options printOptions) (string, error) {
	var render func(tree.Node) (string, error)
	render = func(n tree.Node) (string, error) {
		if n == nil {
			return "", fmt.Errorf("sql: missing printer operand")
		}
		list := func(nodes []tree.Node, separator string) (string, error) {
			parts := make([]string, len(nodes))
			for i, child := range nodes {
				var err error
				parts[i], err = render(child)
				if err != nil {
					return "", err
				}
			}
			return strings.Join(parts, separator), nil
		}
		fields := func(s *structure, names ...string) (string, error) {
			var nodes []tree.Node
			for _, name := range names {
				child := s.One(name)
				if child == nil {
					return "", fmt.Errorf("sql: missing %s in %s", name, n.Info().Kind)
				}
				nodes = append(nodes, child)
			}
			return list(nodes, " ")
		}
		alias := func(s *structure, expr string) (string, error) {
			if child := s.One("alias"); child != nil {
				text, err := render(child)
				return expr + " AS " + text, err
			}
			return expr, nil
		}
		switch node := n.(type) {
		case *p.ErrorNode:
			return "", fmt.Errorf("sql: cannot print diagnostic %q", node.Slot())
		case *Lexeme:
			if node.Info().Kind == NameKind && node.Quoted() {
				return "\"" + strings.ReplaceAll(node.Value(), "\"", "\"\"") + "\"", nil
			}
			if node.Info().Kind == StringKind {
				return "'" + strings.ReplaceAll(node.Value(), "'", "''") + "'", nil
			}
			if node.decode != nil {
				return node.Value(), nil
			}
			switch node.Info().Kind {
			case OperatorKind, DirectionKind, SetModifierKind:
				return node.Value(), nil
			}
			return node.Raw(), nil
		case *File:
			return list(node.children, "; ")
		case *Identifier:
			return list(node.children, ".")
		case *Star:
			return "*", nil
		case *Distinct:
			return "DISTINCT", nil
		case *Projection:
			text, err := render(node.One("expression"))
			if err != nil {
				return "", err
			}
			return alias(node.structure, text)
		case *Table:
			text, err := render(node.One("name"))
			if err != nil {
				return "", err
			}
			return alias(node.structure, text)
		case *Comparison:
			return fields(node.structure, "left", "operator", "right")
		case *Binary:
			if options.arithmetic {
				return fields(node.structure, "left", "operator", "right")
			}
		case *Group:
			if options.arithmetic {
				expression, err := render(node.Expression())
				return "(" + expression + ")", err
			}
		case *ScalarSubquery:
			if options.scalarSubqueries {
				query, err := fields(node.structure, "query")
				return "(" + query + ")", err
			}
		case *DerivedTable:
			if options.derivedTables {
				query, err := fields(node.structure, "query")
				if err != nil {
					return "", err
				}
				name, err := fields(node.structure, "alias")
				return "(" + query + ") AS " + name, err
			}
		case *WithClause:
			if options.ctes {
				entries, err := list(node.children, ", ")
				return "WITH " + entries, err
			}
		case *CTE:
			if options.ctes {
				name, err := fields(node.structure, "name")
				if err != nil {
					return "", err
				}
				if columns := node.Field("columns"); len(columns) != 0 {
					text, err := list(columns, ", ")
					if err != nil {
						return "", err
					}
					name += "(" + text + ")"
				}
				query, err := fields(node.structure, "query")
				return name + " AS (" + query + ")", err
			}
		case *Logical:
			if options.compoundWhere {
				return fields(node.structure, "left", "operator", "right")
			}
		case *PredicateGroup:
			if options.compoundWhere {
				predicate, err := render(node.Predicate())
				return "(" + predicate + ")", err
			}
		case *Not:
			if options.compoundWhere {
				operand, err := render(node.Operand())
				return "NOT " + operand, err
			}
		case *NullTest:
			if options.compoundWhere {
				operand, err := render(node.Operand())
				if err != nil {
					return "", err
				}
				operator, err := render(node.Operator())
				if err != nil {
					return "", err
				}
				text := operand + " " + operator
				if modifier := node.Not(); modifier != nil {
					text += " " + modifier.Value()
				}
				null, err := render(node.Null())
				return text + " " + null, err
			}
		case *Join:
			table, err := render(node.One("table"))
			if err != nil {
				return "", err
			}
			cond, err := render(node.One("condition"))
			return "INNER JOIN " + table + " ON " + cond, err
		case *Order:
			text, err := render(node.One("expression"))
			if err != nil {
				return "", err
			}
			if direction := node.One("direction"); direction != nil {
				d, err := render(direction)
				return text + " " + d, err
			}
			return text, nil
		case *SetGroup:
			if options.groupedSets {
				query, err := render(node.Query())
				return "(" + query + ")", err
			}
		case *SetOperation:
			if !options.setOperations && (!options.union || node.Operator().Value() != "UNION") {
				return "", fmt.Errorf("sql: cannot print %q", node.Info().Kind)
			}
			names := []string{"left", "operator"}
			if node.Modifier() != nil {
				names = append(names, "modifier")
			}
			return fields(node.structure, append(names, "right")...)
		case *Select:
			modifiers, err := list(node.Field("modifiers"), " ")
			if err != nil {
				return "", err
			}
			projections, err := list(node.Projections(), ", ")
			if err != nil {
				return "", err
			}
			if projections == "" {
				return "", fmt.Errorf("sql: empty projections")
			}
			text := ""
			if with := node.One("with"); with != nil {
				clause, err := render(with)
				if err != nil {
					return "", err
				}
				text = clause + " "
			}
			text += "SELECT "
			if modifiers != "" {
				text += modifiers + " "
			}
			text += projections
			from := node.One("from")
			if from == nil && !options.projectionOnly {
				return "", fmt.Errorf("sql: missing printer operand")
			}
			if from != nil {
				relation, err := render(from)
				if err != nil {
					return "", err
				}
				text += " FROM " + relation
			}
			joins, err := list(node.Field("joins"), " ")
			if err != nil {
				return "", err
			}
			if joins != "" {
				text += " " + joins
			}
			if where := node.One("where"); where != nil {
				condition, err := render(where)
				if err != nil {
					return "", err
				}
				text += " WHERE " + condition
			}
			order, err := list(node.Field("order"), ", ")
			if err != nil {
				return "", err
			}
			if order != "" {
				text += " ORDER BY " + order
			}
			suffix, err := list(node.Field("suffix"), " ")
			if err != nil {
				return "", err
			}
			if suffix != "" {
				text += " " + suffix
			}
			return text, nil
		}
		if extension != nil {
			return extension(n, render)
		}
		return "", fmt.Errorf("sql: cannot print %q", n.Info().Kind)
	}
	return render(root)
}
