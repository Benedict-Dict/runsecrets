// Package dotenv parses .env files without ever quoting their contents in errors.
package dotenv

import (
	"fmt"
	"strings"
)

// Var is one variable from a file.
type Var struct {
	Name  string
	Value string
}

// Parse returns the variables in file order. Values are literal: "$" is never
// expanded. Errors carry a line number only, because the line may hold a secret.
func Parse(data string) ([]Var, error) {
	data = strings.TrimPrefix(data, "\uFEFF")
	data = strings.ReplaceAll(data, "\r\n", "\n")
	if i := strings.IndexByte(data, 0); i >= 0 {
		return nil, lineError(1+strings.Count(data[:i], "\n"), "NUL byte in file")
	}

	var vars []Var
	line := 1
	for data != "" {
		start := line
		text, rest, _ := strings.Cut(data, "\n")
		trimmed := strings.TrimSpace(text)
		if trimmed == "" || trimmed[0] == '#' {
			data = rest
			line++
			continue
		}

		eq := strings.IndexByte(text, '=')
		if eq < 0 {
			return nil, lineError(start, `expected NAME=value, found no "="`)
		}
		name := strings.TrimSpace(text[:eq])
		if after, ok := strings.CutPrefix(name, "export"); ok && after != strings.TrimLeft(after, " \t") {
			name = strings.TrimLeft(after, " \t")
		}
		if !ValidName(name) {
			return nil, lineError(start, "invalid variable name")
		}

		raw := text[eq+1:]
		lead := len(raw) - len(strings.TrimLeft(raw, " \t"))
		if lead == len(raw) || (raw[lead] != '"' && raw[lead] != '\'') {
			vars = append(vars, Var{name, unquoted(raw)})
			data = rest
			line++
			continue
		}

		// A quoted value may span lines, so scan the remaining file, not the line.
		body := data[eq+1+lead:]
		value, n, ok := quoted(body)
		if !ok {
			return nil, lineError(start, "unterminated quoted value")
		}
		line += strings.Count(body[:n], "\n")
		tail, rest, _ := strings.Cut(body[n:], "\n")
		if t := strings.TrimSpace(tail); t != "" && t[0] != '#' {
			return nil, lineError(line, "unexpected text after closing quote")
		}
		vars = append(vars, Var{name, value})
		data = rest
		line++
	}
	return vars, nil
}

// ValidName reports whether s is a portable environment variable name.
func ValidName(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		letter := c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		if !letter && (i == 0 || c < '0' || c > '9') {
			return false
		}
	}
	return s != ""
}

// unquoted trims the value and drops a comment, which needs whitespace before "#".
func unquoted(s string) string {
	for i := 1; i < len(s); i++ {
		if s[i] == '#' && (s[i-1] == ' ' || s[i-1] == '\t') {
			s = s[:i]
			break
		}
	}
	return strings.TrimSpace(s)
}

// quoted reads a value that starts with a quote and returns the bytes consumed.
func quoted(s string) (value string, n int, ok bool) {
	quote := s[0]
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		c := s[i]
		if c == quote {
			return b.String(), i + 1, true
		}
		if c != '\\' || quote == '\'' || i+1 == len(s) {
			b.WriteByte(c)
			continue
		}
		i++
		switch s[i] {
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case '"', '\\', '$':
			b.WriteByte(s[i])
		default:
			b.WriteByte('\\')
			b.WriteByte(s[i])
		}
	}
	return "", 0, false
}

func lineError(line int, msg string) error {
	return fmt.Errorf("line %d: %s", line, msg)
}
