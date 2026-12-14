#!/bin/sh
# Regenerate sql/mysql/prosaproof from unmodified pinned MySQL 8.4.0
# sql/sql_yacc.yy (PROSA_MYSQL84_YACC) and sql/lex.h (PROSA_MYSQL84_LEX_H).
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
: "${PROSA_MYSQL84_YACC:?set PROSA_MYSQL84_YACC to pinned MySQL 8.4.0 sql/sql_yacc.yy}"
: "${PROSA_MYSQL84_LEX_H:?set PROSA_MYSQL84_LEX_H to pinned MySQL 8.4.0 sql/lex.h}"

YACC_SHA256="09c33e9144fdd95d73f4a864a55baa1e3002ce6769ae1057cc06240ab70cee74"
LEX_H_SHA256="1114ccc9781bff96a80940090f21afa9ea690363899fea3669c51bbbcd1faa03"
PROOF_DIR="$root/sql/mysql/prosaproof"

(cd "$root" && GOWORK=off go run ./tools/gen-mysql84-prosaproof \
  -lex-h "$PROSA_MYSQL84_LEX_H" \
  -verify-sha256 "$LEX_H_SHA256" \
  -out "$PROOF_DIR/lex_gen.go" \
  -package prosaproof)

sh "$root/tools/prosa.sh" yacc2prosa \
  -in "$PROSA_MYSQL84_YACC" \
  -verify-sha256 "$YACC_SHA256" \
  -select-manifest "$PROOF_DIR/select_manifest.json" \
  -choice-policy longest \
  -out "$PROOF_DIR/mysql84_proof_gen.prosa" \
  -bindings-out "$PROOF_DIR/mysql84_proof.bindings.json"

sh "$root/tools/prosa.sh" generate-go \
  -in "$PROOF_DIR/mysql84_proof_entry.prosa" \
  -select MySQL84Stmt \
  -out "$PROOF_DIR/mysql84_proof_gen.go" \
  -package prosaproof \
  -bindings "$PROOF_DIR/mysql84_proof.bindings.json" \
  -choice-policy longest
