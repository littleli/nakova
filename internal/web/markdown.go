package web

import (
	"bytes"
	"context"
	"html/template"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"

	"github.com/littleli/nakova/internal/git"
)

func renderMarkdown(ctx context.Context, repo Repository, commit string, source []byte) (template.HTML, error) {
	// Default renderer omits raw HTML and dangerous links. Do not enable unsafe
	// HTML, attributes, or user-supplied renderer extensions here.
	md := goldmark.New(goldmark.WithParserOptions(parser.WithAutoHeadingID()))
	doc := md.Parser().Parse(text.NewReader(source))
	dirs := make(map[string][]git.Entry)
	links := 0
	var images []ast.Node
	err := ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		if err := ctx.Err(); err != nil {
			return ast.WalkStop, err
		}
		var dest *[]byte
		switch node := n.(type) {
		case *ast.Link:
			dest = &node.Destination
		case *ast.Image:
			// Documentation images remain alt text: no remote tracking requests,
			// active SVG, or implicit publishing of additional assets.
			images = append(images, n)
			return ast.WalkSkipChildren, nil
		}
		if dest != nil {
			links++
			if links > 256 {
				return ast.WalkStop, git.ErrLimit
			}
			url, err := markdownURL(ctx, repo, commit, string(*dest), dirs)
			if err != nil {
				return ast.WalkStop, err
			}
			*dest = []byte(url)
		}
		return ast.WalkContinue, nil
	})
	if err != nil {
		return "", err
	}
	// Mutate after walking so replacing a node cannot hide its next sibling.
	for _, n := range images {
		n.Parent().ReplaceChild(n.Parent(), n, ast.NewString(n.Text(source)))
	}
	var out bytes.Buffer
	if err := md.Renderer().Render(&out, source, doc); err != nil {
		return "", err
	}
	return template.HTML(out.String()), ctx.Err()
}
