package sql_test

import (
	"crypto/sha256"
	"fmt"
	"io"
	"testing"

	"github.com/stretchr/testify/require"
	scan "github.com/xiam/bytescan"
	p "github.com/xiam/leafkit/parser"
	"github.com/xiam/leafkit/tree"
)

// testInput exposes successively longer prefixes of one immutable snapshot.
type testInput struct {
	text              string
	available, offset int
	final             bool
}

func sourceID(text string) tree.SourceID {
	return tree.SourceID(fmt.Sprintf("reference:%x", sha256.Sum256([]byte(text))))
}

func (in *testInput) ID() tree.SourceID { return sourceID(in.text) }

func (in *testInput) Read(buf []byte) (int, error) {
	if len(buf) == 0 {
		return 0, nil
	}
	if in.offset == in.available {
		if in.final {
			return 0, io.EOF
		}
		return 0, scan.ErrMoreInput
	}
	n := copy(buf, in.text[in.offset:in.available])
	in.offset += n
	return n, nil
}

func configureEngine(t testing.TB, grammar p.Grammar, builders p.Builders[tree.Node]) *p.Engine[tree.Node] {
	t.Helper()
	engine, err := p.Configure(grammar, builders, p.Limits{})
	require.NoError(t, err)
	return engine
}

// parseInput drives one session across every byte boundary before sealing EOF.
func parseInput(t testing.TB, engine *p.Engine[tree.Node], source func(*testInput) (p.Source, error), input string, streamed bool) tree.Node {
	t.Helper()
	in := &testInput{text: input}
	if !streamed {
		in.available, in.final = len(input), true
	}
	src, err := source(in)
	require.NoError(t, err)
	session := engine.Start(src, "")
	if streamed {
		for cut := 0; cut <= len(input); cut++ {
			in.available = cut
			root, status, err := session.Run()
			require.NoError(t, err, "byte %d", cut)
			require.Equal(t, p.Paused, status, "byte %d", cut)
			require.Nil(t, root, "byte %d", cut)
		}
		in.final = true
	}
	root, status, err := session.Run()
	require.NoError(t, err)
	require.Equal(t, p.Done, status)
	require.NotNil(t, root)
	require.Equal(t, tree.Span{Source: in.ID(), End: len(input)}, root.Info().Span)
	require.NoError(t, tree.Validate(root))
	return root
}
