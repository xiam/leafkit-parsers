#include "mb/pg_wchar.h"
#include "nodes/print.h"
#include "parser/parser.h"
#include "parser/scanner.h"

static int
rawprobe(const char *sql)
{
    MemoryContext saved = CurrentMemoryContext;
    volatile int status = 0;

    SetDatabaseEncoding(PG_UTF8);
    if (SetClientEncoding(PG_UTF8) != 0)
        return 2;
    InitializeClientEncoding();
    if (pg_get_client_encoding() != PG_UTF8 || GetDatabaseEncoding() != PG_UTF8)
        return 2;
    standard_conforming_strings = true;
    escape_string_warning = true;
    backslash_quote = BACKSLASH_QUOTE_SAFE_ENCODING;

    PG_TRY();
    {
        puts(nodeToStringWithLocations(raw_parser(sql, RAW_PARSE_DEFAULT)));
    }
    PG_CATCH();
    {
        ErrorData *e;
        MemoryContextSwitchTo(saved);
        e = CopyErrorData();
        FlushErrorState();
        fprintf(stderr, "%s pos=%d %s\n", unpack_sql_state(e->sqlerrcode),
                e->cursorpos, e->message);
        FreeErrorData(e);
        status = 1;
    }
    PG_END_TRY();
    return status;
}
