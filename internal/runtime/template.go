package runtime

import (
	"encoding/json"
	"strings"
)

// TemplatePart is one piece of a parsed string template: either literal text
// or a closed {$...} runtime-expression token. Unmatched or unclosed "{$"
// sequences remain literal text.
type TemplatePart struct {
	Literal string
	Expr    string
}

// IsExpression reports whether the part is a runtime-expression token.
func (p TemplatePart) IsExpression() bool { return p.Expr != "" }

// ParseTemplate splits s into literal text and closed {$...} expression
// tokens. It tracks nested "{$" sequences so an expression containing another
// template token is treated as one token. It is the single template grammar
// shared by condition evaluation/classification and payload rendering.
//
//nolint:gocyclo // intentional brace-depth scan state machine
func ParseTemplate(s string) []TemplatePart {
	var parts []TemplatePart
	var literal strings.Builder

	flush := func() {
		if literal.Len() == 0 {
			return
		}
		parts = append(parts, TemplatePart{Literal: literal.String()})
		literal.Reset()
	}

	for i := 0; i < len(s); {
		startRel := strings.Index(s[i:], "{$")
		if startRel == -1 {
			literal.WriteString(s[i:])
			break
		}
		start := i + startRel
		literal.WriteString(s[i:start])

		braceDepth := 1
		j := start + 2
		for j < len(s) && braceDepth > 0 {
			ch := s[j]
			if ch == '{' && j+1 < len(s) && s[j+1] == '$' {
				braceDepth++
				j += 2
				continue
			}
			if ch == '}' {
				braceDepth--
				if braceDepth == 0 {
					break
				}
			}
			j++
		}
		if braceDepth != 0 {
			literal.WriteString(s[start:])
			break
		}

		flush()
		parts = append(parts, TemplatePart{Expr: s[start : j+1]})
		i = j + 1
	}

	flush()
	return parts
}

// FormatTemplateValue renders an evaluated expression value as the string
// inserted into a template: strings are used verbatim, other JSON values are
// encoded.
func FormatTemplateValue(value any) (string, error) {
	if str, ok := value.(string); ok {
		return str, nil
	}
	data, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return string(data), nil
}
