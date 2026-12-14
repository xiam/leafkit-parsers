#!/bin/sh
# Verify committed sources, with a fresh external generator install.
set -eu
root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
: "${1:?pass an empty absolute directory}"
case "$1" in /*) ;; *) echo 'directory must be absolute' >&2; exit 1;; esac
mkdir -p "$1"
test -z "$(ls -A "$1")"
git -C "$root" archive HEAD | tar -x -C "$1"
cd "$1"
export GOWORK=off
# Build ordinary consumer packages before installing the generator.
go build ./...
go test -count=1 -run '^Example_prosaConsumer$' ./sql/mysql
go test -count=1 -run '^TestFunctionCalls$|^TestNewGrammarMatchesParse$' ./sql/postgresql
test ! -d .tools
# Independent language trees must share a safe cold-cache installation.
go generate ./go &
go_pid=$!
go generate ./markdown &
markdown_pid=$!
go generate ./python/... &
python_pid=$!
go generate ./sql/... &
sql_pid=$!
go_status=0
wait "$go_pid" || go_status=$?
markdown_status=0
wait "$markdown_pid" || markdown_status=$?
python_status=0
wait "$python_pid" || python_status=$?
sql_status=0
wait "$sql_pid" || sql_status=$?
test "$go_status" -eq 0
test "$markdown_status" -eq 0
test "$python_status" -eq 0
test "$sql_status" -eq 0
# Byte-compare all 19 offline-regenerated Go outputs (17 Prosa-emitted + 2
# pg18-keywords-emitted). Upstream-derived proof artifacts that go generate
# does not rewrite (sql/mysql/prosaproof/lex_gen.go, *_proof_gen.prosa, and
# *_proof.bindings.json) are verified separately with pinned upstream sources.
for f in \
  go/rules_gen.go \
  markdown/rules_gen.go \
  python/internal/pylex/rules_gen.go \
  python/prosaproof/python_proof_gen.go \
  sql/core_gen.go \
  sql/lex_gen.go \
  sql/mysql/name_gen.go \
  sql/mysql/join_gen.go \
  sql/mysql/limit_gen.go \
  sql/mysql/prosaproof/mysql84_proof_gen.go \
  sql/tsql/name_gen.go \
  sql/tsql/top_gen.go \
  sql/postgresql/function_call_gen.go \
  sql/postgresql/dialect_gen.go \
  sql/postgresql/keywords_gen.go \
  sql/postgresql/lex_gen.go \
  sql/postgresql/prosaproof/num_rules_gen.go \
  sql/postgresql/prosaproof/pg18_proof_gen.go \
  sql/postgresql/prosaproof/kwlist_gen.go; do
  git -C "$root" show "HEAD:$f" | cmp - "$f"
done
test ! -e sql/postgresql/prosaproof/pg18_proof_report.json
test ! -e sql/mysql/prosaproof/mysql84_proof_report.json
test ! -e python/prosaproof/python_proof_report.json
go test -count=1 -run '^TestEngineImports$' .
go test -count=1 ./sql/internal/prosacheck
go test -count=1 -run '^Test(NoToolchainUnicodeTables|NoLeafKitImports|SourceHasNoInvisibleOrBidirectionalCharacters)$' ./markdown
if [ -n "${PROSA_MYSQL84_YACC:-}" ] && [ -n "${PROSA_MYSQL84_LEX_H:-}" ]; then
  go test -count=1 -run '^TestPinnedMySQL84RegenerationAndFullReconciliationOptIn$' ./sql/mysql/prosaproof
else
  echo "note: PROSA_MYSQL84_YACC/PROSA_MYSQL84_LEX_H unset; sql/mysql/prosaproof/lex_gen.go and upstream proof bindings require pinned-source verification" >&2
fi
