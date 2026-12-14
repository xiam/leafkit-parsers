"""Add the --raw-probe entry point to an extracted PostgreSQL 18.0 tree.

Run it from the directory that holds postgresql-18.0/:

    python3 path/to/rawprobe/inject.py
"""

from pathlib import Path

here = Path(__file__).resolve().parent
main = Path("postgresql-18.0/src/backend/main/main.c")
src = main.read_text()

include = "const char *progname;"
assert src.count(include) == 1
src = src.replace(include, '#include "rawprobe.h"\n\n' + include)

base = "\t(void) set_stack_base();"
assert src.count(base) == 1
src = src.replace(
    base,
    base
    + '\n\n\tif (argc == 3 && strcmp(argv[1], "--raw-probe") == 0)'
    + "\n\t\treturn rawprobe(argv[2]);",
)

main.write_text(src)
(main.parent / "rawprobe.h").write_bytes((here / "rawprobe.h").read_bytes())
