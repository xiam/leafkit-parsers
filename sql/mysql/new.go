package mysql

import (
	parsers "github.com/xiam/leafkit-parsers"
	"github.com/xiam/leafkit-parsers/sql"
	p "github.com/xiam/leafkit/parser"
)

// New returns a MySQL parser at the configured level. It provides Tokens,
// Grammar and Strict; Recognize returns parsers.ErrUnsupportedLevel.
func New(config parsers.Config) (parsers.Parser, error) {
	return sql.NewDialect(sql.Dialect{
		Name:    "mysql",
		Scanner: Scanner,
		Parse:   Parse,
		Classes: map[p.TokenKind]parsers.Class{
			BacktickNameToken: parsers.ClassIdentifier,
		},
	}, config)
}
