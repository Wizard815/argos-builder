package command

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Arg is one argument of a launch command. Name is the canonical flag name
// ("n-gpu-layers"), or "" for a bare positional value. A boolean flag has no
// value; HasValue says which.
type Arg struct {
	Name     string `json:"name"`
	Value    string `json:"value,omitempty"`
	HasValue bool   `json:"has_value,omitempty"`
}

// Env is one environment variable set before the program.
type Env struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// Command is a parsed launch command.
type Command struct {
	Env     []Env  `json:"env"`
	Program string `json:"program"`
	Args    []Arg  `json:"args"`
}

var (
	envAssign = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
	exportRe  = regexp.MustCompile(`^export\s+([A-Za-z_][A-Za-z0-9_]*)=("[^"]*"|'[^']*'|\S*)\s*(;|\n|$)`)
	negNumber = regexp.MustCompile(`^-\d+(\.\d+)?$`)
	shellOps  = map[string]bool{"|": true, "||": true, "&&": true, ";": true, ">": true, ">>": true, "<": true, "&": true}
	optional  = map[string]bool{"on": true, "off": true, "auto": true, "1": true, "0": true, "true": true, "false": true, "enabled": true, "disabled": true}
)

// clean joins backslash line continuations, drops comment lines and turns
// leading "export K=V" lines into K=V assignments.
func clean(raw string) string {
	var keep []string
	for _, ln := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(strings.TrimSpace(ln), "#") {
			continue
		}
		keep = append(keep, ln)
	}
	text := regexp.MustCompile(`\\[ \t]*\n`).ReplaceAllString(strings.Join(keep, "\n"), " ")
	text = strings.TrimSpace(text)
	var env []string
	for {
		m := exportRe.FindStringSubmatch(text)
		if m == nil {
			break
		}
		env = append(env, m[1]+"="+m[2])
		text = strings.TrimSpace(text[len(m[0]):])
	}
	return strings.TrimSpace(strings.Join(append(env, strings.ReplaceAll(text, "\n", " ")), " "))
}

// Split breaks a shell line into words, honouring single quotes, double
// quotes and backslashes the way a POSIX shell does (no expansion).
func Split(s string) ([]string, error) {
	var out []string
	var cur strings.Builder
	inWord := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\'':
			j := strings.IndexByte(s[i+1:], '\'')
			if j < 0 {
				return nil, errors.New("unbalanced single quote")
			}
			cur.WriteString(s[i+1 : i+1+j])
			i += j + 1
			inWord = true
		case c == '"':
			i++
			for ; i < len(s) && s[i] != '"'; i++ {
				if s[i] == '\\' && i+1 < len(s) && strings.IndexByte("\"\\$`", s[i+1]) >= 0 {
					i++
				}
				cur.WriteByte(s[i])
			}
			if i >= len(s) {
				return nil, errors.New("unbalanced double quote")
			}
			inWord = true
		case c == '\\' && i+1 < len(s):
			i++
			cur.WriteByte(s[i])
			inWord = true
		case c == ' ' || c == '\t' || c == '\n':
			if inWord {
				out = append(out, cur.String())
				cur.Reset()
				inWord = false
			}
		default:
			cur.WriteByte(c)
			inWord = true
		}
	}
	if inWord {
		out = append(out, cur.String())
	}
	return out, nil
}

func isFlag(tok string) bool {
	return len(tok) > 1 && tok[0] == '-' && !negNumber.MatchString(tok)
}

// Parse reads a launch command as you would type it in a shell.
func Parse(raw string) (Command, error) {
	toks, err := Split(clean(raw))
	if err != nil {
		return Command{}, err
	}
	for _, t := range toks {
		if shellOps[t] {
			return Command{}, fmt.Errorf("shell operator %q is not supported: paste one command", t)
		}
	}
	var c Command
	i := 0
	if len(toks) > 0 && toks[0] == "env" {
		i = 1
	}
	for ; i < len(toks) && envAssign.MatchString(toks[i]); i++ {
		k, v, _ := strings.Cut(toks[i], "=")
		c.Env = append(c.Env, Env{Key: k, Value: v})
	}
	if i >= len(toks) {
		return Command{}, errors.New("no program found in the command")
	}
	c.Program = toks[i]
	rest := toks[i+1:]
	for j := 0; j < len(rest); j++ {
		tok := rest[j]
		if !isFlag(tok) {
			c.Args = append(c.Args, Arg{Value: tok, HasValue: true})
			continue
		}
		if strings.HasPrefix(tok, "--") && strings.Contains(tok, "=") {
			f, v, _ := strings.Cut(tok, "=")
			c.Args = append(c.Args, Arg{Name: Canonical(f), Value: v, HasValue: true})
			continue
		}
		var next string
		hasNext := j+1 < len(rest)
		if hasNext {
			next = rest[j+1]
		}
		takes := false
		switch KindOf(tok) {
		case Value:
			takes = hasNext
		case Optional:
			takes = hasNext && optional[strings.ToLower(next)]
		case Unknown:
			takes = hasNext && !isFlag(next)
		}
		a := Arg{Name: Canonical(tok)}
		if takes {
			a.Value, a.HasValue = next, true
			j++
		}
		c.Args = append(c.Args, a)
	}
	return c, nil
}

// Get returns the value of the first argument with this name.
func (c Command) Get(name string) (string, bool) {
	for _, a := range c.Args {
		if a.Name == name {
			return a.Value, true
		}
	}
	return "", false
}

// Take removes every argument with this name and returns the first value.
func (c *Command) Take(name string) (string, bool) {
	var val string
	found := false
	kept := c.Args[:0]
	for _, a := range c.Args {
		if a.Name == name {
			if !found {
				val, found = a.Value, true
			}
			continue
		}
		kept = append(kept, a)
	}
	c.Args = kept
	return val, found
}

var safeWord = regexp.MustCompile(`^[\w@%+=:,./${}-]+$`)

// Quote writes one word for a POSIX shell; ${PORT} and the like stay usable.
func Quote(s string) string {
	if s != "" && safeWord.MatchString(s) {
		return s
	}
	if strings.ContainsAny(s, "${") && !strings.ContainsAny(s, "\"\\`") {
		return `"` + s + `"`
	}
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

// Tokens is one argument as shell words, unquoted.
func (a Arg) Tokens() []string {
	if a.Name == "" {
		return []string{a.Value}
	}
	if !a.HasValue {
		return []string{Spelling(a.Name)}
	}
	return []string{Spelling(a.Name), a.Value}
}

// Argv is the program and its arguments, unquoted (no env).
func (c Command) Argv() []string {
	out := []string{c.Program}
	for _, a := range c.Args {
		out = append(out, a.Tokens()...)
	}
	return out
}

// String writes the command for a shell. multiline puts each argument on its
// own line with a backslash continuation and the given indent.
func (c Command) String(multiline bool, indent string) string {
	var head []string
	for _, e := range c.Env {
		head = append(head, e.Key+"="+Quote(e.Value))
	}
	head = append(head, Quote(c.Program))
	parts := []string{strings.Join(head, " ")}
	for _, a := range c.Args {
		var w []string
		for _, t := range a.Tokens() {
			w = append(w, Quote(t))
		}
		parts = append(parts, strings.Join(w, " "))
	}
	if multiline {
		return strings.Join(parts, " \\\n"+indent)
	}
	return strings.Join(parts, " ")
}
