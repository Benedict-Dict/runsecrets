package dotenv

import (
	"reflect"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	tests := map[string]struct {
		in   string
		want []Var
	}{
		"empty":               {"", nil},
		"comments and blanks": {"# c\n\n  # d\nA=1\n", []Var{{"A", "1"}}},
		"no final newline":    {"A=1", []Var{{"A", "1"}}},
		"bom and crlf":        {"\uFEFFA=1\r\nB=2\r\n", []Var{{"A", "1"}, {"B", "2"}}},
		"export":              {"export A=1\nexport\tB=2\nexported=3", []Var{{"A", "1"}, {"B", "2"}, {"exported", "3"}}},
		"spaces around equal": {" A = 1 ", []Var{{"A", "1"}}},
		"empty values":        {"A=\nB= # c\nC=\"\"", []Var{{"A", ""}, {"B", ""}, {"C", ""}}},
		"hash":                {"A=a#b\nB=a #b\nC=#b", []Var{{"A", "a#b"}, {"B", "a"}, {"C", "#b"}}},
		"literal characters":  {"A=p$x${Y}`z`\\n=\"'", []Var{{"A", "p$x${Y}`z`\\n=\"'"}}},
		"single quotes":       {`A='a \n # "b" $C' # c`, []Var{{"A", `a \n # "b" $C`}}},
		"double quotes":       {`A="a\n\t\"b\" \$C \\ \d"`, []Var{{"A", "a\n\t\"b\" $C \\ \\d"}}},
		"multiline":           {"K=\"-----BEGIN\nabc\n-----END\"\nB=2", []Var{{"K", "-----BEGIN\nabc\n-----END"}, {"B", "2"}}},
		"duplicates in order": {"A=1\nA=2", []Var{{"A", "1"}, {"A", "2"}}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := Parse(tt.in)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestParseErrorsHideContents(t *testing.T) {
	tests := map[string]struct{ in, line string }{
		"no equals":         {"A=1\nhunter2", "line 2:"},
		"bad name":          {"hunter2-x=1", "line 1:"},
		"starts with digit": {"1hunter2=1", "line 1:"},
		"no name":           {"=hunter2", "line 1:"},
		"unterminated":      {"A=1\nB=\"hunter2\nC=3", "line 2:"},
		"text after quote":  {"A=\"x\ny\" hunter2", "line 2:"},
		"nul":               {"A=1\nB=hunter2\x00", "line 2:"},
		"after multiline":   {"A='x\ny'\nhunter2", "line 3:"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := Parse(tt.in)
			if err == nil {
				t.Fatal("expected an error")
			}
			if !strings.HasPrefix(err.Error(), tt.line) || strings.Contains(err.Error(), "hunter2") {
				t.Errorf("bad error: %v", err)
			}
		})
	}
}

func FuzzParse(f *testing.F) {
	f.Add("A=1\nB=\"x\\n\"\nexport C='y'")
	f.Add("A=\"\\")
	f.Fuzz(func(t *testing.T, in string) {
		vars, err := Parse(in)
		if err != nil {
			return
		}
		for _, v := range vars {
			if !ValidName(v.Name) || strings.IndexByte(v.Value, 0) >= 0 {
				t.Errorf("invalid variable %q", v)
			}
		}
	})
}
