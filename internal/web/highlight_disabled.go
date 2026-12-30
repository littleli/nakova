//go:build !highlight

package web

import (
	"context"
	"html/template"
)

func highlightAvailable() bool                                                  { return false }
func highlightLanguage(string) string                                           { return "" }
func highlightSource(context.Context, string, []string) ([]template.HTML, bool) { return nil, false }
