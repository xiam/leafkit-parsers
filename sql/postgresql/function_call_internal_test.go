package postgresql

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/xiam/bytescan/cursor"
	"github.com/xiam/leafkit-parsers/sql"
	adapter "github.com/xiam/leafkit/adapter/bytescan"
	p "github.com/xiam/leafkit/parser"
	"github.com/xiam/leafkit/tree"
)

func TestRecursiveCallRegistration(t *testing.T) {
	require.Error(t, prosaRegisterRules(nil))
	existing := p.Tok(p.Word("host"))
	rules := map[string]p.Rule{"host": existing, "prosaFunctionCall": existing}
	require.Error(t, prosaRegisterRules(rules))
	require.Len(t, rules, 2)
	rules = map[string]p.Rule{"host": existing}
	require.NoError(t, prosaRegisterRules(rules))
	require.Len(t, rules, 2)
	require.Error(t, prosaRegisterRules(rules))
	require.Len(t, rules, 2)
	require.Contains(t, Grammar().Rules, "prosaFunctionCall")
}

func TestRecursiveCallDepthLimit(t *testing.T) {
	// Use the actual SQL grammar/scanner and concrete call builder with a small
	// LeafKit depth budget. The public Engine retains its existing defaults.
	parse := func(text string) (tree.Node, error) {
		snap := sql.NewSnapshot("limited", text)
		engine, err := p.Configure(Grammar(), sql.Builders(snap, buildFunctionCall), p.Limits{Depth: 256, Steps: 100000})
		if err != nil {
			return nil, err
		}
		cur := cursor.NewReader(strings.NewReader(text))
		source, err := adapter.New(snap.ID(), Scanner(cur), cur, p.Request{}, sql.Trivia())
		if err != nil {
			return nil, err
		}
		root, _, err := engine.Start(source, "").Run()
		return root, err
	}
	deep := "SELECT " + strings.Repeat("f(", 1000) + "x" + strings.Repeat(")", 1000)
	root, err := parse(deep)
	require.ErrorIs(t, err, p.ErrLimit)
	require.ErrorContains(t, err, "depth")
	require.Nil(t, root)
	root, err = parse("SELECT f(g(x), y)")
	require.NoError(t, err)
	require.Empty(t, sql.Diagnostics(root))
	require.NoError(t, tree.Validate(root))
}
