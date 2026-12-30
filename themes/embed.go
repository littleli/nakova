// Package themes contains the bundled, CSS-only visitor palettes.
package themes

import (
	"embed"
	"fmt"
)

//go:embed */style.css CATPPUCCIN-LICENSE
var files embed.FS

type Theme struct{ ID, Name string }

func Catalog() []Theme {
	return []Theme{
		{"neon-retro-noir", "Neon Retro Noir"},
		{"cyberpunk-2077", "Cyberpunk 2077"},
		{"catppuccin-dark", "Catppuccin Dark · Mocha"},
		{"catppuccin-light", "Catppuccin Light · Latte"},
		{"mint-tea", "Mint Tea"},
	}
}
func CSS(id string) ([]byte, error) {
	for _, theme := range Catalog() {
		if theme.ID == id {
			return files.ReadFile(id + "/style.css")
		}
	}
	return nil, fmt.Errorf("unknown theme %q", id)
}
