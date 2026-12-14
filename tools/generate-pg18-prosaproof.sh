#!/bin/sh
# Regenerate sql/postgresql/prosaproof from unmodified pinned PostgreSQL REL_18_0
# gram.y (passed via PROSA_PG18_GRAM_Y) and checked-in sql/postgresql/testdata/pg18_kwlist.h.
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
: "${PROSA_PG18_GRAM_Y:?set PROSA_PG18_GRAM_Y to pinned PostgreSQL REL_18_0 src/backend/parser/gram.y}"

GRAM_SHA256="7e548b673a1e03eb3a56c5eb9ad92d8e11095fac76e14cb258ca851f58274724"
PROOF_DIR="$root/sql/postgresql/prosaproof"

AUG_TMP=$(mktemp "${TMPDIR:-/tmp}/pg18_kwlist_augment.XXXXXX")
trap 'rm -f "$AUG_TMP"' EXIT

(cd "$root" && GOWORK=off go run ./tools/pg18-keywords \
  -kwlist sql/postgresql/testdata/pg18_kwlist.h \
  -kwlist-out sql/postgresql/prosaproof/kwlist_gen.go \
  -augment-out "$AUG_TMP")

if command -v sha256sum >/dev/null 2>&1; then
  AUG_SHA256=$(sha256sum "$AUG_TMP" | awk '{print $1}')
else
  AUG_SHA256=$(shasum -a 256 "$AUG_TMP" | awk '{print $1}')
fi

sh "$root/tools/prosa.sh" yacc2prosa \
  -in "$PROSA_PG18_GRAM_Y" \
  -verify-sha256 "$GRAM_SHA256" \
  -augment "$AUG_TMP" \
  -augment-sha256 "$AUG_SHA256" \
  -select-manifest "$PROOF_DIR/select_manifest.json" \
  -choice-policy longest \
  -out "$PROOF_DIR/pg18_proof_gen.prosa" \
  -bindings-out "$PROOF_DIR/pg18_proof.bindings.json"

sh "$root/tools/prosa.sh" generate-go \
  -in "$PROOF_DIR/pg18_proof_entry.prosa" \
  -select PG18Stmt \
  -out "$PROOF_DIR/pg18_proof_gen.go" \
  -package prosaproof \
  -bindings "$PROOF_DIR/pg18_proof.bindings.json" \
  -choice-policy longest
