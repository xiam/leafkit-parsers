package prosaproof

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	p "github.com/xiam/leafkit/parser"
)

// CorpusCase declares one Python 3.12.3 test module together with its
// predeclared slice eligibility. Differential comparison NEVER downgrades an
// unexpected rejection of an InSlice: true case to OutcomeOutOfSlice.
type CorpusCase struct {
	Name            string
	Source          string
	ExpectValid     bool   // Expected CPython v3.12.3 ast.parse validity
	InSlice         bool   // Predeclared slice eligibility
	ExclusionReason string // Required when InSlice == false
}

// classifyDifferential enforces strict predeclared InSlice eligibility:
//   - InSlice == false -> OutcomeOutOfSlice (valid in CPython, intentionally excluded from slice)
//   - InSlice == true && oracleValid == (proofOutcome == OutcomeAccepted) -> OutcomeAccepted / OutcomeRejected (match)
//   - InSlice == true && proofOutcome == OutcomeLimit -> OutcomeLimit
//   - InSlice == true && oracleValid != (proofOutcome == OutcomeAccepted) -> OutcomeMismatch (FAIL)
func classifyDifferential(tc CorpusCase, oracleValid bool, proof Outcome) (matched bool, bucket Outcome) {
	if !tc.InSlice {
		return true, OutcomeOutOfSlice
	}
	if proof == OutcomeLimit {
		return false, OutcomeLimit
	}
	proofValid := proof == OutcomeAccepted
	if oracleValid == proofValid {
		return true, proof
	}
	return false, OutcomeMismatch
}

var pythonCorpus = []CorpusCase{
	// --- Admitted statements & control flow (InSlice: true, ExpectValid: true) ---
	{
		Name:        "empty_module",
		Source:      "",
		ExpectValid: true,
		InSlice:     true,
	},
	{
		Name:        "comments_and_blank_lines_only",
		Source:      "# leading comment\n\n   # indented comment\n",
		ExpectValid: true,
		InSlice:     true,
	},
	{
		Name:        "imports_and_from_imports",
		Source:      "import os, sys as system\nfrom collections.abc import (Mapping, Sequence as Seq,)\nfrom ..pkg import *\n",
		ExpectValid: true,
		InSlice:     true,
	},
	{
		Name:        "assignments_annotated_augmented_unpacking",
		Source:      "a = b = 1\nx: int = 42\n(y): list[int]\nobj.attr: str = 'ok'\nx += 1\nfirst, *mid, last = [1, 2, 3, 4]\n",
		ExpectValid: true,
		InSlice:     true,
	},
	{
		Name:        "def_and_async_def_decorators_type_params_annotations",
		Source:      "@dec1\n@dec2(1, key='v')\ndef fn[T: int, *Ts, **P](a: int, /, b: str = 'x', *args: int, c: bool = True, **kwargs: object) -> T:\n    return a\n\nasync def fetch(url: str) -> bytes:\n    data = await get(url)\n    return data\n",
		ExpectValid: true,
		InSlice:     true,
	},
	{
		Name:        "class_with_decorators_bases_and_type_params",
		Source:      "@dataclass\nclass Box[T](Generic[T], metaclass=Meta):\n    value: T\n    def get(self) -> T:\n        return self.value\n",
		ExpectValid: true,
		InSlice:     true,
	},
	{
		Name:        "if_elif_else_nested",
		Source:      "if x > 0:\n    y = 1\nelif x == 0:\n    y = 0\nelse:\n    y = -1\n",
		ExpectValid: true,
		InSlice:     true,
	},
	{
		Name:        "for_async_for_while_else",
		Source:      "for i, item in enumerate(items):\n    if item is None:\n        continue\n    if item < 0:\n        break\nelse:\n    done = True\n\nasync def consume(src):\n    async for chunk in src:\n        yield chunk\n\nwhile n > 0:\n    n -= 1\nelse:\n    pass\n",
		ExpectValid: true,
		InSlice:     true,
	},
	{
		Name:        "try_except_except_star_else_finally",
		Source:      "try:\n    work()\nexcept ValueError as err:\n    handle(err)\nexcept (KeyError, IndexError):\n    fallback()\nexcept:\n    raise\nelse:\n    ok = True\nfinally:\n    cleanup()\n\ntry:\n    group_work()\nexcept* ValueError as eg:\n    handle(eg)\nfinally:\n    done()\n",
		ExpectValid: true,
		InSlice:     true,
	},
	{
		Name:        "with_and_async_with_parenthesized",
		Source:      "with open('a') as f, open('b') as g:\n    data = f.read()\n\nwith (\n    ctx1() as a,\n    ctx2() as b,\n):\n    use(a, b)\n\nasync def run():\n    async with lock():\n        pass\n",
		ExpectValid: true,
		InSlice:     true,
	},
	{
		Name:        "simple_statements_semicolons_and_scope",
		Source:      "def outer():\n    global g1, g2\n    x = 1\n    def inner():\n        nonlocal x\n        x = 2; assert x == 2, 'bad'; del a[0], b.c\n        raise RuntimeError('boom') from None\n    return inner\n",
		ExpectValid: true,
		InSlice:     true,
	},
	{
		Name:        "match_case_patterns_and_guards",
		Source:      "match cmd:\n    case 0 | 1 as n if n > 0:\n        handle(n)\n    case [head, *tail]:\n        seq(head, tail)\n    case Point(x, y=0):\n        pt(x)\n    case _:\n        default()\n",
		ExpectValid: true,
		InSlice:     true,
	},
	{
		Name:        "soft_keywords_as_ordinary_identifiers",
		Source:      "match = 1\ncase = 2\ntype = 3\n_ = match + case + type\ndef match(case, type):\n    return case + type + _\n",
		ExpectValid: true,
		InSlice:     true,
	},
	{
		Name:        "type_alias_statement_pep695",
		Source:      "type Vector[T] = list[T]\ntype Callback[**P, R] = Callable[P, R]\n",
		ExpectValid: true,
		InSlice:     true,
	},
	{
		Name:        "list_comprehension",
		Source:      "xs = [x * 2 for x in items if x > 0]\n",
		ExpectValid: true,
		InSlice:     true,
	},
	{
		Name:        "set_comprehension",
		Source:      "s = {x for x in xs}\n",
		ExpectValid: true,
		InSlice:     true,
	},
	{
		Name:        "dict_comprehension_and_genexp",
		Source:      "d = {k: v for k, v in pairs}\ng = (x for row in matrix for x in row)\n",
		ExpectValid: true,
		InSlice:     true,
	},
	{
		Name:        "async_comprehension",
		Source:      "async def ag(src):\n    return [x async for x in src if x]\n",
		ExpectValid: true,
		InSlice:     true,
	},
	{
		Name:        "lambda_and_walrus_ternary",
		Source:      "f = lambda x, y=1, /, z=2, *a, k=3, **kw: x + y if (w := z) > 0 else -w\n",
		ExpectValid: true,
		InSlice:     true,
	},
	{
		Name:        "boolean_and_chained_comparisons",
		Source:      "val = a < b <= c and d not in e or not p is not q\n",
		ExpectValid: true,
		InSlice:     true,
	},
	{
		Name:        "bitwise_shift_arithmetic_and_matmul",
		Source:      "bits = (1 << 3 | 0xFF & 0b1010 ^ ~0o7) + 2 ** 3 // 2 @ m\n",
		ExpectValid: true,
		InSlice:     true,
	},
	{
		Name:        "strings_bytes_and_concatenation",
		Source:      "s = 'hello' \" world\" '''\nmulti\n''' r'raw\\n'\nb = b'bytes' rb'rawb'\n",
		ExpectValid: true,
		InSlice:     true,
	},
	{
		Name:        "numbers_and_containers",
		Source:      "nums = 0, 0_0, 1_000, 3.14, .5, 1., 1e-3, 2.5e+2, 4j, 1.5J, ...\nct = [], (), (1,), {1, 2}, {'a': 1, **other}, None, True, False\n",
		ExpectValid: true,
		InSlice:     true,
	},
	{
		Name:        "slices_and_subscripts",
		Source:      "sl = arr[1:10:2, :5, ...]\n",
		ExpectValid: true,
		InSlice:     true,
	},
	{
		Name:        "yield_and_yield_from",
		Source:      "def gen():\n    x = yield 1\n    yield from other()\n    return x\n",
		ExpectValid: true,
		InSlice:     true,
	},
	{
		Name:        "explicit_line_continuation_and_no_trailing_newline",
		Source:      "total = 1 + \\\n    2 + \\\n    3",
		ExpectValid: true,
		InSlice:     true,
	},
	{
		Name:        "explicit_continuation_indented_block",
		Source:      "if True:\n    \\\n    pass\n    pass\n",
		ExpectValid: true,
		InSlice:     true,
	},
	{
		Name:        "explicit_continuation_mixed_depth_and_blank_line",
		Source:      "if True:\n  \\\n    pass\n  \\\n\n  pass\n",
		ExpectValid: true,
		InSlice:     true,
	},
	{
		Name:        "explicit_continuation_leading_tab_followed_by_eight_spaces",
		Source:      "if True:\n\t\\\n        pass\n        pass\n",
		ExpectValid: true,
		InSlice:     true,
	},
	{
		Name:        "type_comment_treated_as_trivia",
		Source:      "def add(a, b):\n    # type: (int, int) -> int\n    return a + b  # type: ignore\n",
		ExpectValid: true,
		InSlice:     true,
	},
	{
		Name:        "valid_other_id_start_u2118",
		Source:      "\u2118 = 1\n",
		ExpectValid: true,
		InSlice:     true,
	},

	// --- Syntax rejections (InSlice: true, ExpectValid: false) ---
	{
		Name:        "reject_non_xid_other_id_start_u309b",
		Source:      "\u309b = 1\n",
		ExpectValid: false,
		InSlice:     true,
	},
	{
		Name:        "reject_non_xid_other_id_start_u309c",
		Source:      "\u309c = 1\n",
		ExpectValid: false,
		InSlice:     true,
	},
	{
		Name:        "reject_explicit_continuation_leading_tab_followed_by_tab",
		Source:      "if True:\n\t\\\n    pass\n\tpass\n",
		ExpectValid: false,
		InSlice:     true,
	},
	{
		Name:        "reject_explicit_continuation_at_eof_stmt",
		Source:      "x = 1\\\n",
		ExpectValid: false,
		InSlice:     true,
	},
	{
		Name:        "reject_explicit_continuation_at_eof_only",
		Source:      "\\\n",
		ExpectValid: false,
		InSlice:     true,
	},
	{
		Name:        "reject_missing_colon_if",
		Source:      "if x\n    pass\n",
		ExpectValid: false,
		InSlice:     true,
	},
	{
		Name:        "reject_bad_unindent",
		Source:      "if x:\n    a = 1\n  b = 2\n",
		ExpectValid: false,
		InSlice:     true,
	},
	{
		Name:        "reject_unexpected_indent",
		Source:      "    x = 1\n",
		ExpectValid: false,
		InSlice:     true,
	},
	{
		Name:        "reject_mixed_tabs_and_spaces",
		Source:      "if True:\n\tpass\n        pass\n",
		ExpectValid: false,
		InSlice:     true,
	},
	{
		Name:        "reject_try_without_handler",
		Source:      "try:\n    pass\n",
		ExpectValid: false,
		InSlice:     true,
	},
	{
		Name:        "reject_relaxed_cut_augassign_missing_rhs",
		Source:      "x +=\n",
		ExpectValid: false,
		InSlice:     true,
	},
	{
		Name:        "reject_relaxed_cut_walrus_missing_rhs",
		Source:      "(x := )\n",
		ExpectValid: false,
		InSlice:     true,
	},
	{
		Name:        "reject_relaxed_cut_for_missing_iter",
		Source:      "for x in :\n    pass\n",
		ExpectValid: false,
		InSlice:     true,
	},
	{
		Name:        "reject_relaxed_cut_async_for_missing_iter",
		Source:      "async def f():\n    async for x in :\n        pass\n",
		ExpectValid: false,
		InSlice:     true,
	},
	{
		Name:        "reject_relaxed_cut_async_for_if_clause_missing_iter",
		Source:      "async def f():\n    return [x async for x in ]\n",
		ExpectValid: false,
		InSlice:     true,
	},
	{
		Name:        "reject_relaxed_cut_for_if_clause_missing_iter",
		Source:      "xs = [x for x in ]\n",
		ExpectValid: false,
		InSlice:     true,
	},
	{
		Name:        "reject_relaxed_forced_error_def_missing_parens",
		Source:      "def f:\n    pass\n",
		ExpectValid: false,
		InSlice:     true,
	},
	{
		Name:        "reject_relaxed_forced_error_def_missing_colon",
		Source:      "def f()\n    pass\n",
		ExpectValid: false,
		InSlice:     true,
	},
	{
		Name:        "reject_relaxed_forced_error_async_def_missing_parens",
		Source:      "async def f:\n    pass\n",
		ExpectValid: false,
		InSlice:     true,
	},
	{
		Name:        "reject_relaxed_forced_error_async_def_missing_colon",
		Source:      "async def f()\n    pass\n",
		ExpectValid: false,
		InSlice:     true,
	},
	{
		Name:        "reject_relaxed_forced_error_else_missing_colon",
		Source:      "if x:\n    pass\nelse\n    pass\n",
		ExpectValid: false,
		InSlice:     true,
	},
	{
		Name:        "reject_relaxed_forced_error_try_missing_colon",
		Source:      "try\n    pass\nfinally:\n    pass\n",
		ExpectValid: false,
		InSlice:     true,
	},
	{
		Name:        "reject_relaxed_forced_error_try_except_missing_colon",
		Source:      "try\n    pass\nexcept Exception:\n    pass\n",
		ExpectValid: false,
		InSlice:     true,
	},
	{
		Name:        "reject_relaxed_forced_error_try_except_star_missing_colon",
		Source:      "try\n    pass\nexcept* Exception:\n    pass\n",
		ExpectValid: false,
		InSlice:     true,
	},
	{
		Name:        "reject_relaxed_forced_error_finally_missing_colon",
		Source:      "try:\n    pass\nfinally\n    pass\n",
		ExpectValid: false,
		InSlice:     true,
	},
	{
		Name:        "reject_leading_zero_int",
		Source:      "x = 01\n",
		ExpectValid: false,
		InSlice:     true,
	},
	{
		Name:        "reject_number_followed_by_ident",
		Source:      "x = 123abc\n",
		ExpectValid: false,
		InSlice:     true,
	},
	{
		Name:        "reject_unclosed_paren",
		Source:      "x = (1 + 2\n",
		ExpectValid: false,
		InSlice:     true,
	},

	// --- Predeclared out-of-slice cases (InSlice: false, ExpectValid: true in CPython) ---
	{
		Name:            "out_of_slice_fstring_interpolation",
		Source:          "msg = f'hello {name!r}'\n",
		ExpectValid:     true,
		InSlice:         false,
		ExclusionReason: "f-string interpolation lexer (FSTRING_START/MIDDLE/END) is deferred out of initial slice",
	},
	{
		Name:            "out_of_slice_dotted_match_value_pattern",
		Source:          "match c:\n    case Color.RED:\n        pass\n",
		ExpectValid:     true,
		InSlice:         false,
		ExclusionReason: "attr/value_pattern excluded in select_manifest.json due to indirect left-recursive attr <-> name_or_attr cycle",
	},
	{
		Name:            "out_of_slice_mapping_kv_pattern",
		Source:          "match obj:\n    case {'k': v}:\n        pass\n",
		ExpectValid:     true,
		InSlice:         false,
		ExclusionReason: "key_value_pattern/items_pattern transitively excluded because key_value_pattern references attr",
	},
	{
		Name:            "out_of_slice_warned_numeric_keyword_adjacency",
		Source:          "x = 1and 2\n",
		ExpectValid:     true,
		InSlice:         false,
		ExclusionReason: "CPython 3.12 accepts numeric-keyword adjacency with a SyntaxWarning; proof scanner rejects any identifier follower immediately abutting a numeric literal",
	},
}

func TestCorpusOffline(t *testing.T) {
	outOfSliceCount := 0
	for _, tc := range pythonCorpus {
		t.Run(tc.Name, func(t *testing.T) {
			if !tc.InSlice && strings.TrimSpace(tc.ExclusionReason) == "" {
				t.Fatalf("InSlice=false case %q must declare a non-empty ExclusionReason", tc.Name)
			}
			res := Parse(tc.Source)
			matched, bucket := classifyDifferential(tc, tc.ExpectValid, res.Outcome)
			if !tc.InSlice {
				if bucket != OutcomeOutOfSlice {
					t.Fatalf("expected OutcomeOutOfSlice, got %q", bucket)
				}
				if res.Outcome != OutcomeRejected {
					t.Fatalf("expected predeclared out-of-slice case to fail closed as rejected, got %q", res.Outcome)
				}
				outOfSliceCount++
				return
			}
			if !matched || bucket == OutcomeMismatch {
				t.Fatalf("differential mismatch on InSlice=true case %q: expectValid=%v proofOutcome=%q err=%v", tc.Name, tc.ExpectValid, res.Outcome, res.Err)
			}
			if tc.ExpectValid && res.Root == nil {
				t.Fatalf("accepted case %q returned nil Root", tc.Name)
			}
		})
	}
	if outOfSliceCount < 3 {
		t.Fatalf("expected at least 3 predeclared OutOfSlice cases, got %d", outOfSliceCount)
	}
}

func TestDifferentialHarnessFailsOnInSliceFalseRejection(t *testing.T) {
	// Self-test required by #60: injecting a deliberate false rejection on an
	// InSlice: true case MUST classify as OutcomeMismatch (never OutcomeOutOfSlice)
	// and fail the differential check.
	tc := CorpusCase{
		Name:        "injected_false_rejection_probe",
		Source:      "if True:\n    pass\n",
		ExpectValid: true,
		InSlice:     true,
	}
	matched, bucket := classifyDifferential(tc, true, OutcomeRejected)
	if matched || bucket != OutcomeMismatch {
		t.Fatalf("expected (matched=false, bucket=OutcomeMismatch) on injected false rejection, got (matched=%v, bucket=%q)", matched, bucket)
	}
	// Also verify false acceptance on an invalid InSlice: true input yields OutcomeMismatch.
	badTC := CorpusCase{
		Name:        "injected_false_acceptance_probe",
		Source:      "if True\n    pass\n",
		ExpectValid: false,
		InSlice:     true,
	}
	matched2, bucket2 := classifyDifferential(badTC, false, OutcomeAccepted)
	if matched2 || bucket2 != OutcomeMismatch {
		t.Fatalf("expected (matched=false, bucket=OutcomeMismatch) on injected false acceptance, got (matched=%v, bucket=%q)", matched2, bucket2)
	}
}

func TestOracleVersionGateExactRelease(t *testing.T) {
	// Exact pinned CPython v3.12.3 (3, 12, 3, "final", 0) passes.
	if err := CheckOracleVersion(PinnedCPythonVersion); err != nil {
		t.Fatalf("exact pinned version %s must pass version gate: %v", PinnedCPythonVersion, err)
	}

	// Same-minor different-patch (3.12.4 vs 3.12.3) and prerelease mismatches
	// MUST fail closed before any corpus cases execute.
	mismatches := []CPythonVersion{
		{Major: 3, Minor: 12, Micro: 4, ReleaseLevel: "final", Serial: 0},
		{Major: 3, Minor: 12, Micro: 2, ReleaseLevel: "final", Serial: 0},
		{Major: 3, Minor: 12, Micro: 3, ReleaseLevel: "candidate", Serial: 1},
		{Major: 3, Minor: 12, Micro: 3, ReleaseLevel: "final", Serial: 1},
		{Major: 3, Minor: 14, Micro: 0, ReleaseLevel: "final", Serial: 0},
	}
	for _, bad := range mismatches {
		if err := CheckOracleVersion(bad); err == nil {
			t.Errorf("expected version gate failure for %s (pinned %s), got nil", bad, PinnedCPythonVersion)
		}
	}

	// Verify runDifferentialWithOracle enforces the version gate BEFORE executing any case.
	corpusExecuted := false
	err := runDifferentialWithOracle(
		CPythonVersion{Major: 3, Minor: 12, Micro: 4, ReleaseLevel: "final", Serial: 0},
		pythonCorpus,
		func(_ string) (bool, error) {
			corpusExecuted = true
			return true, nil
		},
	)
	if err == nil {
		t.Fatal("expected runDifferentialWithOracle to fail on 3.12.4 vs pinned 3.12.3")
	}
	if corpusExecuted {
		t.Fatal("oracle version gate must fail before any corpus cases execute")
	}
}

func runDifferentialWithOracle(version CPythonVersion, cases []CorpusCase, oracleFn func(string) (bool, error)) error {
	if err := CheckOracleVersion(version); err != nil {
		return err
	}
	for _, tc := range cases {
		oracleValid, err := oracleFn(tc.Source)
		if err != nil {
			return err
		}
		res := Parse(tc.Source)
		matched, bucket := classifyDifferential(tc, oracleValid, res.Outcome)
		if !matched {
			return &differentialError{Case: tc.Name, Bucket: bucket, OracleValid: oracleValid, ProofOutcome: res.Outcome, Err: res.Err}
		}
	}
	return nil
}

type differentialError struct {
	Case         string
	Bucket       Outcome
	OracleValid  bool
	ProofOutcome Outcome
	Err          error
}

func (e *differentialError) Error() string {
	return e.Case + ": " + string(e.Bucket)
}

func TestParseWithLimitsEnforcesStepBudget(t *testing.T) {
	tight := p.Limits{Steps: 5}
	res := ParseWithLimits("def f(x):\n    return x + 1\n", tight)
	if res.Outcome != OutcomeLimit {
		t.Fatalf("expected OutcomeLimit under Steps=5, got %q (err=%v)", res.Outcome, res.Err)
	}
}

func TestDifferentialCPythonOracleOptIn(t *testing.T) {
	pyBin := strings.TrimSpace(os.Getenv("PROSA_PYTHON_ORACLE"))
	if pyBin == "" {
		t.Skip("set PROSA_PYTHON_ORACLE=python3 (exact CPython " + PinnedCPythonTag + ") to run live ast.parse differential oracle")
	}

	verCmd := exec.Command(pyBin, "-c", `import json, sys; v = sys.version_info; print(json.dumps({"major": v.major, "minor": v.minor, "micro": v.micro, "releaselevel": v.releaselevel, "serial": v.serial}))`)
	verOut, err := verCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("query oracle version failed: %v\n%s", err, verOut)
	}
	var gotVer CPythonVersion
	if err := json.Unmarshal(bytes.TrimSpace(verOut), &gotVer); err != nil {
		t.Fatalf("decode oracle version JSON %q: %v", verOut, err)
	}
	if err := CheckOracleVersion(gotVer); err != nil {
		t.Fatalf("oracle version gate refused run: %v", err)
	}

	// Run all corpus cases in one batch Python invocation for speed and determinism.
	type batchReq struct {
		Name   string `json:"name"`
		Source string `json:"source"`
	}
	reqs := make([]batchReq, len(pythonCorpus))
	for i, tc := range pythonCorpus {
		reqs[i] = batchReq{Name: tc.Name, Source: tc.Source}
	}
	reqBytes, err := json.Marshal(reqs)
	if err != nil {
		t.Fatal(err)
	}
	script := `import ast, json, sys, warnings
warnings.simplefilter("ignore", SyntaxWarning)
items = json.loads(sys.stdin.read())
out = {}
for item in items:
    try:
        ast.parse(item["source"])
        out[item["name"]] = True
    except SyntaxError:
        out[item["name"]] = False
print(json.dumps(out))
`
	oracleCmd := exec.Command(pyBin, "-c", script)
	oracleCmd.Stdin = bytes.NewReader(reqBytes)
	var oracleStdout, oracleStderr bytes.Buffer
	oracleCmd.Stdout = &oracleStdout
	oracleCmd.Stderr = &oracleStderr
	if err := oracleCmd.Run(); err != nil {
		t.Fatalf("CPython ast.parse oracle batch failed: %v\nstdout: %s\nstderr: %s", err, oracleStdout.String(), oracleStderr.String())
	}
	var oracleResults map[string]bool
	if err := json.Unmarshal(bytes.TrimSpace(oracleStdout.Bytes()), &oracleResults); err != nil {
		t.Fatalf("decode oracle results: %v\nstdout: %s\nstderr: %s", err, oracleStdout.String(), oracleStderr.String())
	}

	for _, tc := range pythonCorpus {
		t.Run(tc.Name, func(t *testing.T) {
			oracleValid, ok := oracleResults[tc.Name]
			if !ok {
				t.Fatalf("missing oracle result for %q", tc.Name)
			}
			if oracleValid != tc.ExpectValid {
				t.Fatalf("corpus expectation stale vs live CPython %s on %q: ExpectValid=%v, oracle=%v", PinnedCPythonTag, tc.Name, tc.ExpectValid, oracleValid)
			}
			res := Parse(tc.Source)
			matched, bucket := classifyDifferential(tc, oracleValid, res.Outcome)
			if !matched {
				t.Fatalf("differential %s on %q: CPython %s=%v, proof=%q (err=%v)", bucket, tc.Name, PinnedCPythonTag, oracleValid, res.Outcome, res.Err)
			}
		})
	}
}

func TestPinnedCPythonRegenerationAndFullReconciliationOptIn(t *testing.T) {
	gramPath := strings.TrimSpace(os.Getenv("PROSA_PYTHON_GRAM"))
	if gramPath == "" {
		t.Skip("set PROSA_PYTHON_GRAM=/path/to/cpython-" + PinnedCPythonTag + "/Grammar/python.gram to run pinned regeneration and full reconciliation")
	}
	rootDir, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	tmpDir := t.TempDir()
	prosaOut := filepath.Join(tmpDir, "python_proof_gen.prosa")
	bindingsOut := filepath.Join(tmpDir, "python_proof.bindings.json")
	reportOut := filepath.Join(tmpDir, "python_proof_report.json")

	cmd := exec.Command("go", "run", "./tools/gen-python-prosaproof",
		"-prosa-sh", "tools/prosa.sh",
		"-gram", gramPath,
		"-verify-sha256", PinnedGrammarSHA256,
		"-manifest", "python/prosaproof/select_manifest.json",
		"-prosa-out", prosaOut,
		"-bindings-out", bindingsOut,
		"-report-out", reportOut,
	)
	cmd.Dir = rootDir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("gen-python-prosaproof failed: %v\n%s", err, out)
	}

	// Verify byte-identical regeneration of python_proof_gen.prosa and python_proof.bindings.json.
	gotProsa, err := os.ReadFile(prosaOut)
	if err != nil {
		t.Fatal(err)
	}
	wantProsa, err := os.ReadFile("python_proof_gen.prosa")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotProsa, wantProsa) {
		t.Fatal("regenerated python_proof_gen.prosa differs from committed artifact")
	}

	gotBindings, err := os.ReadFile(bindingsOut)
	if err != nil {
		t.Fatal(err)
	}
	wantBindings, err := os.ReadFile("python_proof.bindings.json")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotBindings, wantBindings) {
		t.Fatal("regenerated python_proof.bindings.json differs from committed artifact")
	}

	// Verify 100% production & alternative accounting and manifest coverage in full report.
	repBytes, err := os.ReadFile(reportOut)
	if err != nil {
		t.Fatal(err)
	}
	var rep struct {
		Compilable         bool `json:"compilable"`
		TotalOriginalRules int  `json:"totalOriginalRules"`
		TotalOriginalAlts  int  `json:"totalOriginalAlts"`
		RetainedRuleCount  int  `json:"retainedRuleCount"`
		RetainedAltCount   int  `json:"retainedAltCount"`
		ExcludedRuleCount  int  `json:"excludedRuleCount"`
		ExcludedAltCount   int  `json:"excludedAltCount"`
		ExcludedRules      []struct {
			Rule string `json:"rule"`
		} `json:"excludedRules"`
		ExcludedAlts []struct {
			Rule     string `json:"rule"`
			AltIndex int    `json:"altIndex"`
		} `json:"excludedAlts"`
		RelaxedCuts             []any `json:"relaxedCuts"`
		RelaxedForcedErrors     []any `json:"relaxedForcedErrors"`
		UnsupportedCuts         []any `json:"unsupportedCuts"`
		UnsupportedForcedErrors []any `json:"unsupportedForcedErrors"`
		UnsupportedLookaheads   []any `json:"unsupportedLookaheads"`
		LeftRecursiveCycles     []any `json:"leftRecursiveCycles"`
	}
	if err := json.Unmarshal(repBytes, &rep); err != nil {
		t.Fatal(err)
	}
	if !rep.Compilable {
		t.Fatalf("expected compilable=true in full report")
	}
	if rep.RetainedRuleCount+rep.ExcludedRuleCount != rep.TotalOriginalRules {
		t.Fatalf("rule accounting mismatch: %d + %d != %d", rep.RetainedRuleCount, rep.ExcludedRuleCount, rep.TotalOriginalRules)
	}
	if rep.RetainedAltCount+rep.ExcludedAltCount != rep.TotalOriginalAlts {
		t.Fatalf("alt accounting mismatch: %d + %d != %d", rep.RetainedAltCount, rep.ExcludedAltCount, rep.TotalOriginalAlts)
	}
	if len(rep.UnsupportedCuts) != 0 || len(rep.UnsupportedForcedErrors) != 0 || len(rep.UnsupportedLookaheads) != 0 || len(rep.LeftRecursiveCycles) != 0 {
		t.Fatalf("unexpected unresolved semantic diagnostics in full report: %+v", rep)
	}
	if len(rep.RelaxedCuts) == 0 || len(rep.RelaxedForcedErrors) == 0 {
		t.Fatalf("expected explicit relaxed cut and forced-error accounting, got cuts=%d forced=%d", len(rep.RelaxedCuts), len(rep.RelaxedForcedErrors))
	}
	excludedRules := make(map[string]bool, len(rep.ExcludedRules))
	for _, r := range rep.ExcludedRules {
		excludedRules[r.Rule] = true
	}
	for _, want := range []string{
		"fstring_replacement_field",
		"fstring_conversion",
		"fstring_full_format_spec",
		"fstring_format_spec",
	} {
		if !excludedRules[want] {
			t.Fatalf("expected deferred f-string rule %q in report.excludedRules", want)
		}
	}
	hasExcludedAlt := func(rule string, idx int) bool {
		for _, a := range rep.ExcludedAlts {
			if a.Rule == rule && a.AltIndex == idx {
				return true
			}
		}
		return false
	}
	if !hasExcludedAlt("fstring_middle", 0) {
		t.Fatalf("expected fstring_middle alt 0 in report.excludedAlts")
	}
	if !hasExcludedAlt("func_type_comment", 0) {
		t.Fatalf("expected func_type_comment alt 0 in report.excludedAlts")
	}
}
