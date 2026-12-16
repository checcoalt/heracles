package nodesignals

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// TestScriptConstantsAccepts checks every accepted form of a literal
// assignment, and that the lexer skips what only looks like one.
func TestScriptConstantsAccepts(t *testing.T) {
	cases := []struct {
		name, src string
		want      []string
	}{
		{"tuple", `SENSORS = ("level", "flow")`, []string{"level", "flow"}},
		{"list", `SENSORS = ['level']`, []string{"level"}},
		{"trailing comma", `SENSORS = ("level",)`, []string{"level"}},
		{"empty tuple", `SENSORS = ()`, nil},
		{"empty list", `SENSORS = []`, nil},
		{"multi line with comments", "SENSORS = (\n    \"a\",  # first\n    # nothing here\n    'b',\n)\n", []string{"a", "b"}},
		{"backslash continuation", "SENSORS = \\\n    (\"a\",)\n", []string{"a"}},
		{"triple quotes", `SENSORS = ("""a""", '''b''')`, []string{"a", "b"}},
		{"raw string", `SENSORS = (r"a\d",)`, []string{`a\d`}},
		{"unicode prefix", `SENSORS = (u"a",)`, []string{"a"}},
		{"escapes", `SENSORS = ("a\x41\u00e9\101\t",)`, []string{"aA\u00e9A\t"}},
		{"adjacent literals concatenate", `SENSORS = ("le" 'vel',)`, []string{"level"}},
		{"annotated", `SENSORS: tuple[str, ...] = ("a",)`, []string{"a"}},
		{"trailing comment", `SENSORS = ("a",)  # the level`, []string{"a"}},
		{"no trailing newline", "SENSORS = (\"a\",)", []string{"a"}},
		{"crlf line endings", "x = 1\r\nSENSORS = (\r\n  \"a\",\r\n)\r\n", []string{"a"}},
		{
			"look-alikes in strings and comments are skipped",
			"\"\"\"Docs.\nSENSORS = ('x',)\n\"\"\"\n# SENSORS = ('y',)\ns = 'SENSORS = (\"z\",)'\nSENSORS = ('a',)\n",
			[]string{"a"},
		},
		{"used but not bound elsewhere", "SENSORS = ('a',)\ndef outputs(state, inputs):\n    return {n: 0 for n in SENSORS}\nprint(SENSORS)\n", []string{"a"}},
		{"f-string with nested quotes elsewhere", "x = f\"{d[\"k\"]} {y:>{w}} {{lit}}\"\nSENSORS = ('a',)\n", []string{"a"}},
		{"other names", "SENSORS_EXTRA = 1\nMY_SENSORS = ('q',)\nSENSORS = ('a',)\n", []string{"a"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ScriptConstants([]byte(tc.src), "plant.py", "SENSORS")
			if err != nil {
				t.Fatalf("ScriptConstants: %v", err)
			}
			if !reflect.DeepEqual(got["SENSORS"], tc.want) {
				t.Errorf("SENSORS = %q, want %q", got["SENSORS"], tc.want)
			}
		})
	}
}

// TestScriptConstantsRefuses checks each refused form fails with a
// *ScriptError naming the file and the line.
func TestScriptConstantsRefuses(t *testing.T) {
	cases := []struct {
		name, src string
		line      int
		want      string
	}{
		{"f-string", `SENSORS = (f"a",)`, 1, "f-string"},
		{"bytes", `SENSORS = (b"a",)`, 1, "bytes"},
		{"name element", "\nSENSORS = (LEVEL,)", 2, `"LEVEL"`},
		{"number element", `SENSORS = (1,)`, 1, `"1"`},
		{"call", `SENSORS = tuple(["a"])`, 1, "parenthesized tuple or a list"},
		{"bare tuple", `SENSORS = "a", "b"`, 1, "parenthesized tuple or a list"},
		{"parenthesized string", `SENSORS = ("a")`, 1, "trailing comma"},
		{"set", `SENSORS = {"a"}`, 1, "parenthesized tuple or a list"},
		{"missing comma", "SENSORS = (\n  \"a\"\n  x\n)", 3, "commas"},
		{"reassigned", "SENSORS = ('a',)\n\nSENSORS = ('b',)\n", 3, "first at line 1"},
		{"augmented", "SENSORS = ('a',)\nSENSORS += ('b',)\n", 2, "augmented"},
		{"mutated", "SENSORS = ['a']\nSENSORS.append('b')\n", 2, "changed"},
		{"unpacked", "SENSORS, X = ('a',), 1\n", 1, "unpacked"},
		{"indented", "if True:\n    SENSORS = ('a',)\n", 2, "module level"},
		{"annotation only", "SENSORS: tuple[str, ...]\n", 1, "without a value"},
		{"code after the literal", `SENSORS = ("a",); X = 1`, 1, "end its line"},
		{"comprehension", `SENSORS = [s for s in ("a",)]`, 1, `"s"`},
		{"unterminated string", "SENSORS = ('a,)\n", 1, "unterminated"},
		{"stray backslash", "x = 1 \\ 2\n", 1, "backslash"},
		{"named escape", `SENSORS = ("\N{BULLET}",)`, 1, `\N`},
		{"not utf-8", "SENSORS = ('\xff',)", 1, "UTF-8"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ScriptConstants([]byte(tc.src), "plant.py", "SENSORS")
			var se *ScriptError
			if !errors.As(err, &se) {
				t.Fatalf("err = %v, want a *ScriptError", err)
			}
			if se.File != "plant.py" || se.Line != tc.line || !strings.Contains(se.Error(), tc.want) {
				t.Errorf("err = %q (line %d), want plant.py line %d containing %q", se.Error(), se.Line, tc.line, tc.want)
			}
		})
	}
}

// TestScriptConstantsMissing checks a constant never assigned is
// ErrConstantMissing naming the constant, after the others were read.
func TestScriptConstantsMissing(t *testing.T) {
	_, err := ScriptConstants([]byte("SENSORS = ('a',)\n"), "plant.py", "SENSORS", "ACTUATORS")
	if !errors.Is(err, ErrConstantMissing) || !strings.Contains(err.Error(), "ACTUATORS") || !strings.Contains(err.Error(), "plant.py") {
		t.Fatalf("err = %v, want ErrConstantMissing naming ACTUATORS in plant.py", err)
	}
}

// TestScriptConstantsReadsSeveral checks two constants read together.
func TestScriptConstantsReadsSeveral(t *testing.T) {
	src := "INPUTS = ('level',)\nOUTPUTS = [\n    'inflow',\n    'alarm',\n]\n"
	got, err := ScriptConstants([]byte(src), "plc.py", "INPUTS", "OUTPUTS")
	if err != nil {
		t.Fatalf("ScriptConstants: %v", err)
	}
	want := map[string][]string{"INPUTS": {"level"}, "OUTPUTS": {"inflow", "alarm"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestScriptConstantsLexesTheRest checks the lexer reads the rest of a
// script, however written, without mistaking it for the constant.
func TestScriptConstantsLexesTheRest(t *testing.T) {
	src := strings.Join([]string{
		`x = 2 ** 3; x **= 2; x //= 2; x >>= 1; x <<= 1; y = x -> 1 if x != 2 else x @ x`,
		`s = r"a\"b" + R'\n' + rb"\x00" + Br'z' + U"u" + T"t"`,
		`z = "esc \' \" \\ \a \b \f \n \r \v \q \
continued"`,
		"q = f'''{\nx\n}''' + f\"{'{'}\"",
		`w = "\x41A\U00000041\0\12"`,
		`r = r"""raw \
newline"""`,
		`if x:`,
		`    SENSORS_COPY = SENSORS`,
		`def f(SENSORS=()): return SENSORS`,
		`SENSORS = ("a",)`,
		`print(SENSORS[0])`,
		`SENSORS == ("a",)`,
		``,
	}, "\n")
	got, err := ScriptConstants([]byte(src), "plant.py", "SENSORS")
	if err != nil {
		t.Fatalf("ScriptConstants: %v", err)
	}
	if !reflect.DeepEqual(got["SENSORS"], []string{"a"}) {
		t.Errorf("SENSORS = %q", got["SENSORS"])
	}
}

// TestScriptConstantsLexerErrors checks the lexer's own refusals, each with
// its line.
func TestScriptConstantsLexerErrors(t *testing.T) {
	cases := []struct {
		name, src string
		line      int
		want      string
	}{
		{"unterminated triple", "x = '''a\nb", 1, "unterminated"},
		{"string cut at the end", `x = "a\`, 1, "unterminated"},
		{"truncated hex", `x = "\x4`, 1, "truncated"},
		{"invalid hex", `x = "\xzz"`, 1, "invalid"},
		{"rune out of range", `x = "\UFFFFFFFF"`, 1, "invalid"},
		{"unterminated replacement", "x = f'{a\n", 1, "unterminated"},
		{"annotation to the end of file", "SENSORS: tuple", 1, "without a value"},
		{"crlf continuation then stray backslash", "x = 1 \\\r\n  + 2 \\ 3", 2, "backslash"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ScriptConstants([]byte(tc.src), "p.py", "SENSORS")
			var se *ScriptError
			if !errors.As(err, &se) || se.Line != tc.line || !strings.Contains(se.Reason, tc.want) {
				t.Fatalf("err = %v, want a *ScriptError at line %d containing %q", err, tc.line, tc.want)
			}
		})
	}
}

// TestScriptConstantsStringValues checks each escape decodes as Python
// decodes it, and that a raw string keeps a backslash-newline.
func TestScriptConstantsStringValues(t *testing.T) {
	cases := []struct{ name, literal, want string }{
		{"octal", `"\101\0"`, "A\x00"},
		{"unknown escape kept", `"\q"`, `\q`},
		{"quotes and backslash", `"\'\"\\"`, `'"\`},
		{"control escapes", `"\a\b\f\n\r\t\v"`, "\a\b\f\n\r\t\v"},
		{"line continuation", "\"a\\\nb\"", "ab"},
		{"raw line continuation", "r\"a\\\nb\"", "a\\\nb"},
		{"raw keeps an escaped quote", `r"a\"b"`, `a\"b`},
		{"wide escapes", `"A\U00000042"`, "AB"},
		{"triple with newline", "'''a\nb'''", "a\nb"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ScriptConstants([]byte("SENSORS = ("+tc.literal+",)\n"), "p.py", "SENSORS")
			if err != nil {
				t.Fatalf("ScriptConstants: %v", err)
			}
			if !reflect.DeepEqual(got["SENSORS"], []string{tc.want}) {
				t.Errorf("value = %q, want %q", got["SENSORS"], tc.want)
			}
		})
	}
}
