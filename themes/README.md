# Additional themes

All five CSS-only palettes are embedded in Nakova and can be selected in the
header's **Theme** menu. Choose a palette and press **Apply**; it takes effect
immediately and persists in a browser cookie. No restart or theme directory is
needed. Your current view and query parameters are preserved.

For an operator-provided starting palette, run from this checkout (or an
extracted release package):

```sh
./bin/nakova -repo cgit=../cgit -theme themes/neon-retro-noir
```

| Directory | Appearance |
| --- | --- |
| `neon-retro-noir` | Near-black, neon magenta/cyan, monospace UI and restrained header glow |
| `cyberpunk-2077` | Cyberpunk 2077-inspired yellow/cyan accents, blue-black panels and square controls |
| `catppuccin-dark` | Catppuccin Mocha with mauve accents |
| `catppuccin-light` | Catppuccin Latte with mauve accents |
| `mint-tea` | Light cream, mint surfaces and deep green links |

All themes explicitly set light or dark mode and define diff colors. Their
appearance stays consistent regardless of the operating system's preference.
No external fonts, images, JavaScript or asset build are required. **Server
default** follows `-theme` (or Caddy's `theme` option); **Default (system)** uses
the embedded system-aware base stylesheet. Explicit visitor palettes replace
the server's custom CSS, while custom HTML templates remain in use. Editing an
operator theme's files still requires a restart/reload, as before. All five
editable theme directories are also included in standalone release packages.

The Cyberpunk theme is an original interpretation of the game's color language,
without game assets or logos. Catppuccin palette values come from the
[official palette](https://github.com/catppuccin/palette); diff-background tints
and some light-theme status colors are adjusted for readability. See
`CATPPUCCIN-LICENSE` for the upstream palette attribution.
