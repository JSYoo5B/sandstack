package policy

import (
	"strings"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

type tokenKind int

const (
	checkToken tokenKind = iota
	andExprToken
	orExprToken
	andToken
	orToken
	notToken
	leftParenToken
	rightParenToken
	stringToken
)

type token struct {
	kind  tokenKind
	check Check
}

func Parse(rule string) Check {
	if rule == "" {
		return trueCheck{}
	}
	var state parseState
	for _, tok := range tokenize(rule) {
		state.shift(tok)
	}
	if len(state.stack) != 1 || state.stack[0].check == nil {
		return falseCheck{}
	}
	return state.stack[0].check
}

func tokenize(rule string) []token {
	var tokens []token
	for _, field := range strings.FieldsFunc(rule, pythontext.IsSpace) {
		clean := strings.TrimLeft(field, "(")
		for range len(field) - len(clean) {
			tokens = append(tokens, token{kind: leftParenToken})
		}
		if clean == "" {
			continue
		}
		tok := clean
		clean = strings.TrimRight(tok, ")")
		trail := len(tok) - len(clean)

		switch strings.ToLower(clean) {
		case "and":
			tokens = append(tokens, token{kind: andToken})
		case "or":
			tokens = append(tokens, token{kind: orToken})
		case "not":
			tokens = append(tokens, token{kind: notToken})
		case "":
		default:
			if len(tok) >= 2 && (tok[0] == '"' || tok[0] == '\'') && tok[0] == tok[len(tok)-1] {
				tokens = append(tokens, token{kind: stringToken})
			} else {
				tokens = append(tokens, token{kind: checkToken, check: parseCheck(clean)})
			}
		}

		for range trail {
			tokens = append(tokens, token{kind: rightParenToken})
		}
	}
	return tokens
}

func parseCheck(rule string) Check {
	switch rule {
	case "!":
		return falseCheck{}
	case "@":
		return trueCheck{}
	}
	kind, match, ok := strings.Cut(rule, ":")
	if !ok {
		return falseCheck{}
	}
	switch kind {
	case "rule":
		return &ruleCheck{match: match}
	case "role":
		return &roleCheck{match: match}
	case "http", "https":
		return falseCheck{}
	}
	return newGenericCheck(kind, match)
}

type parseState struct {
	stack []token
}

func (s *parseState) shift(tok token) {
	s.stack = append(s.stack, tok)
	s.reduce()
}

func (s *parseState) reduce() {
	for s.reduceOnce() {
	}
}

func (s *parseState) reduceOnce() bool {
	n := len(s.stack)
	if n >= 3 {
		a, b, c := s.stack[n-3], s.stack[n-2], s.stack[n-1]
		switch {
		case a.kind == leftParenToken && c.kind == rightParenToken &&
			(b.kind == checkToken || b.kind == andExprToken || b.kind == orExprToken):
			s.replace(3, token{kind: checkToken, check: b.check})
			return true
		case a.kind == checkToken && b.kind == andToken && c.kind == checkToken:
			s.replace(3, token{kind: andExprToken, check: &andCheck{rules: []Check{a.check, c.check}}})
			return true
		case a.kind == andExprToken && b.kind == andToken && c.kind == checkToken:
			and := a.check.(*andCheck)
			and.rules = append(and.rules, c.check)
			s.replace(3, token{kind: andExprToken, check: and})
			return true
		case a.kind == orExprToken && b.kind == andToken && c.kind == checkToken:
			or := a.check.(*orCheck)
			last := or.rules[len(or.rules)-1]
			or.rules = or.rules[:len(or.rules)-1]
			if and, ok := last.(*andCheck); ok {
				and.rules = append(and.rules, c.check)
				or.rules = append(or.rules, and)
			} else {
				or.rules = append(or.rules, &andCheck{rules: []Check{last, c.check}})
			}
			s.replace(3, token{kind: orExprToken, check: or})
			return true
		case (a.kind == checkToken || a.kind == andExprToken) && b.kind == orToken && c.kind == checkToken:
			s.replace(3, token{kind: orExprToken, check: &orCheck{rules: []Check{a.check, c.check}}})
			return true
		case a.kind == orExprToken && b.kind == orToken && c.kind == checkToken:
			or := a.check.(*orCheck)
			or.rules = append(or.rules, c.check)
			s.replace(3, token{kind: orExprToken, check: or})
			return true
		}
	}
	if n >= 2 {
		a, b := s.stack[n-2], s.stack[n-1]
		if a.kind == notToken && b.kind == checkToken {
			s.replace(2, token{kind: checkToken, check: &notCheck{rule: b.check}})
			return true
		}
	}
	return false
}

func (s *parseState) replace(count int, tok token) {
	s.stack = append(s.stack[:len(s.stack)-count], tok)
}
