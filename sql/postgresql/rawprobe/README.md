# PostgreSQL raw-parse probe

These two files add a `--raw-probe` option to a PostgreSQL 18.0 backend
binary. The option parses one SQL string with PostgreSQL's own grammar and
prints the raw parse tree. The
[porting recipe](../porting-recipe.md) uses it as the oracle for its matrix.

The probe starts no database. It reads no catalog and runs no SQL.

- [`rawprobe.h`](rawprobe.h) is the entry point. It sets UTF-8 encodings and
  the standard string modes, calls `raw_parser`, and prints the tree with
  node locations.
- [`inject.py`](inject.py) copies the header into the source tree and adds
  the option to `src/backend/main/main.c`.

## Build

You need a C compiler, `make`, Bison, Flex and GNU M4. Run these commands in
an empty directory. Replace `path/to` with the path of this directory.

```sh
curl -fsSLO https://ftp.postgresql.org/pub/source/v18.0/postgresql-18.0.tar.bz2
echo "0d5b903b1e5fe361bca7aa9507519933773eb34266b1357c4e7780fdee6d6078  postgresql-18.0.tar.bz2" | sha256sum -c
tar -xjf postgresql-18.0.tar.bz2
python3 path/to/rawprobe/inject.py
cd postgresql-18.0
export LC_ALL=C
./configure --without-icu --without-readline --without-zlib --without-llvm
make -j4 -C src/backend generated-headers
make -j4 -C src/port libpgport_srv.a
make -j4 -C src/common libpgcommon_srv.a
make -j4 -C src/backend
```

## Run

```sh
./src/backend/postgres --raw-probe 'SELECT id FROM users FETCH FIRST 2 ROWS ONLY'
```

| Exit code | Meaning | Output |
| --- | --- | --- |
| 0 | PostgreSQL accepted the input. | The raw tree on standard output. |
| 1 | The raw parser reported an error. | SQLSTATE, cursor position and message on standard error. |
| 2 | The probe could not set UTF-8 encodings. | None. |

The digest of the binary depends on your toolchain. To check a build, compare
the source digests and the probe output with the recipe.
