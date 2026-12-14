package postgresql_test

import (
	"crypto/sha256"
	"fmt"
	"io"
	"testing"

	"github.com/stretchr/testify/require"
	scan "github.com/xiam/bytescan"
	"github.com/xiam/bytescan/cursor"
	"github.com/xiam/leafkit-parsers/sql"
	pg "github.com/xiam/leafkit-parsers/sql/postgresql"
	adapter "github.com/xiam/leafkit/adapter/bytescan"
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

func snapshot(text string) *sql.Snapshot {
	return sql.NewSnapshot(sourceID(text), text)
}

// parse drives one session across every byte boundary before sealing EOF.
// Whole input exercises the public complete-buffer entry point.
func parse(t testing.TB, input string, streamed bool) tree.Node {
	t.Helper()
	snap := snapshot(input)
	if !streamed {
		root, err := pg.Parse(snap)
		require.NoError(t, err)
		checkTree(t, snap, root)
		return root
	}

	engine, err := pg.Engine(snap)
	require.NoError(t, err)
	in := &testInput{text: input}
	cur := cursor.NewReader(in)
	src, err := adapter.New(snap.ID(), pg.Scanner(cur), cur, p.Request{}, sql.Trivia())
	require.NoError(t, err)
	session := engine.Start(src, "")
	for cut := 0; cut <= len(input); cut++ {
		in.available = cut
		root, status, err := session.Run()
		require.NoError(t, err, "byte %d", cut)
		require.Equal(t, p.Paused, status, "byte %d", cut)
		require.Nil(t, root, "byte %d", cut)
	}
	in.final = true
	root, status, err := session.Run()
	require.NoError(t, err)
	require.Equal(t, p.Done, status)
	checkTree(t, snap, root)
	return root
}

func checkTree(t testing.TB, snap *sql.Snapshot, root tree.Node) {
	t.Helper()
	require.NotNil(t, root)
	require.Equal(t, tree.Span{Source: snap.ID(), End: len(snap.Text())}, root.Info().Span)
	require.NoError(t, tree.Validate(root))
}
