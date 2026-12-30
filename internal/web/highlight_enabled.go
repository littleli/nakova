//go:build highlight

package web

import (
	"context"
	"html"
	"html/template"
	"path"
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
)

func highlightAvailable() bool { return true }
func highlightLanguage(filename string) string {
	if l := lexers.Match(path.Base(filename)); l != nil {
		return l.Config().Name
	}
	return ""
}

func tokenClass(t chroma.TokenType) string {
	switch {
	case t.InCategory(chroma.Comment):
		return "syn-comment"
	case t.InCategory(chroma.Keyword):
		return "syn-keyword"
	case t.InSubCategory(chroma.LiteralString):
		return "syn-string"
	case t.InSubCategory(chroma.LiteralNumber):
		return "syn-number"
	case t.InSubCategory(chroma.NameFunction):
		return "syn-function"
	case t.InCategory(chroma.Operator):
		return "syn-operator"
	default:
		return ""
	}
}

// Only escaped token text and fixed classes become trusted markup. Verify
// complete source coverage before formatting; lexer failures use plain text.
func highlightSource(ctx context.Context, filename string, lines []string) (out []template.HTML, ok bool) {
	defer func() {
		if recover() != nil {
			out = nil
			ok = false
		}
	}()
	code := strings.Join(lines, "\n")
	if len(code) > MaxHighlightBytes {
		return nil, false
	}
	lexer := lexers.Match(path.Base(filename))
	if lexer == nil {
		return nil, false
	}
	iterator, err := chroma.Coalesce(lexer).Tokenise(&chroma.TokeniseOptions{State: "root", EnsureLF: false}, code)
	if err != nil {
		return nil, false
	}
	var tokens []chroma.Token
	var check strings.Builder
	for {
		if ctx.Err() != nil {
			return nil, false
		}
		token := iterator()
		if token == chroma.EOF {
			break
		}
		if len(tokens) >= 50000 || check.Len()+len(token.Value) > len(code)+1 {
			return nil, false
		}
		tokens = append(tokens, token)
		check.WriteString(token.Value)
	}
	if check.String() != code && check.String() != code+"\n" {
		return nil, false
	}
	rows := make([]strings.Builder, len(lines))
	index, remaining := 0, len(code)
	for _, token := range tokens {
		if ctx.Err() != nil {
			return nil, false
		}
		value := token.Value
		if len(value) > remaining {
			value = value[:remaining]
		}
		remaining -= len(value)
		class := tokenClass(token.Type)
		parts := strings.Split(value, "\n")
		for i, part := range parts {
			if index >= len(rows) {
				if part != "" {
					return nil, false
				}
				continue
			}
			if part != "" {
				if class != "" {
					rows[index].WriteString(`<span class="` + class + `">`)
				}
				rows[index].WriteString(html.EscapeString(part))
				if class != "" {
					rows[index].WriteString("</span>")
				}
			}
			if i < len(parts)-1 {
				index++
			}
		}
	}
	out = make([]template.HTML, len(rows))
	for i := range rows {
		out[i] = template.HTML(rows[i].String())
	}
	return out, true
}
