#!/bin/sh
# Regenerate python/prosaproof mechanical grammar proof artifacts from an
# unmodified local copy of pinned CPython v3.12.3 Grammar/python.gram.
#
# Usage:
#   PROSA_PYTHON_GRAM=/path/to/cpython-v3.12.3/Grammar/python.gram sh tools/generate-python-prosaproof.sh
set -eu
root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
: "${PROSA_PYTHON_GRAM:?set PROSA_PYTHON_GRAM to an unmodified copy of CPython v3.12.3 Grammar/python.gram}"
PINNED_SHA256="d7aa9691655c941c4db497fe4461fc033b6e958b8aa39644ebdd0e2a214ab883"

cd "$root"
export GOWORK=off
go run ./tools/gen-python-prosaproof \
  -prosa-sh tools/prosa.sh \
  -gram "$PROSA_PYTHON_GRAM" \
  -verify-sha256 "$PINNED_SHA256" \
  -manifest python/prosaproof/select_manifest.json \
  -prosa-out python/prosaproof/python_proof_gen.prosa \
  -bindings-out python/prosaproof/python_proof.bindings.json

go generate ./python/prosaproof
