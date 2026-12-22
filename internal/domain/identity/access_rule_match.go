package identity

import (
	"strings"
	"unicode/utf8"
)

const accessRuleMatchBudget = 1000000

func AccessRulesAllow(rules []AccessRule, service, method, path string) bool {
	budget := accessRuleMatchBudget
	for _, rule := range rules {
		if rule.Method == method && rule.Service == service && matchAccessRulePath(path, rule.Path, &budget) {
			return true
		}
		if budget <= 0 {
			return false
		}
	}
	return false
}

type pathTokenKind int

const (
	literalToken pathTokenKind = iota
	segmentToken
	recursiveToken
)

type pathToken struct {
	kind    pathTokenKind
	literal rune
}

func tokenizeAccessRulePath(pattern string) []pathToken {
	var tokens []pathToken
	for i := 0; i < len(pattern); {
		rest := pattern[i:]
		end := strings.IndexByte(rest, '}')
		switch {
		case rest[0] == '{' && end > 0:
			tokens = append(tokens, pathToken{kind: segmentToken})
			i += end + 1
		case strings.HasPrefix(rest, "**"):
			if len(tokens) == 0 || tokens[len(tokens)-1].kind != recursiveToken {
				tokens = append(tokens, pathToken{kind: recursiveToken})
			}
			i += 2
		case rest[0] == '*':
			tokens = append(tokens, pathToken{kind: segmentToken})
			i++
		case rest[0] == '{' || rest[0] == '}':
			i++
		default:
			literal, size := utf8.DecodeRuneInString(rest)
			tokens = append(tokens, pathToken{kind: literalToken, literal: literal})
			i += size
		}
	}
	return tokens
}

// A state i >= 0 is about to match tokens[i]; -(i+1) is inside the segment
// token i after at least one character.
func accessRuleClosure(tokens []pathToken, start int) []int {
	var reached []int
	seen := map[int]bool{}
	todo := []int{start}
	for len(todo) > 0 {
		state := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if seen[state] {
			continue
		}
		seen[state] = true
		reached = append(reached, state)
		if state < 0 {
			todo = append(todo, -state)
		} else if state < len(tokens) && tokens[state].kind == recursiveToken {
			todo = append(todo, state+1)
		}
	}
	return reached
}

func matchAccessRulePath(path, pattern string, budget *int) bool {
	if *budget <= 0 {
		return false
	}
	tokens := tokenizeAccessRulePath(pattern)
	count := len(tokens)
	required := 0
	for _, token := range tokens {
		if token.kind != recursiveToken {
			required++
		}
	}
	if utf8.RuneCountInString(path) < required {
		return false
	}
	if count > 0 && tokens[count-1].kind == literalToken {
		if last, _ := utf8.DecodeLastRuneInString(path); path == "" || last != tokens[count-1].literal {
			return false
		}
	}

	closures := map[int][]int{}
	closure := func(state int) []int {
		if _, found := closures[state]; !found {
			closures[state] = accessRuleClosure(tokens, state)
		}
		return closures[state]
	}
	states := map[int]bool{}
	for _, state := range closure(0) {
		states[state] = true
	}
	for _, char := range path {
		*budget -= 1 + len(states)
		if *budget <= 0 {
			return false
		}
		step := map[int]bool{}
		for state := range states {
			switch {
			case state < 0:
				if char != '/' {
					step[state] = true
				}
			case state == count:
			case tokens[state].kind == literalToken:
				if char == tokens[state].literal {
					step[state+1] = true
				}
			case tokens[state].kind == segmentToken:
				if char != '/' {
					step[-(state + 1)] = true
				}
			case char != '\n':
				step[state] = true
			}
		}
		if len(step) == 0 {
			return false
		}
		states = map[int]bool{}
		for state := range step {
			reached := closure(state)
			for _, next := range reached {
				states[next] = true
			}
			*budget -= len(reached)
		}
	}
	return states[count]
}
