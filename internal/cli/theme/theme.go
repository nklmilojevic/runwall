// Package theme defines built-in color skins and custom hex overrides for runwall-cli.
package theme

import "strings"

// Palette holds the 25 semantic swatches used throughout the TUI.
type Palette struct {
	Name      string
	Rosewater string
	Flamingo  string
	Pink      string
	Mauve     string
	Red       string
	Maroon    string
	Peach     string
	Yellow    string
	Green     string
	Teal      string
	Sky       string
	Sapphire  string
	Blue      string
	Lavender  string
	Text      string
	Subtext1  string
	Subtext0  string
	Overlay1  string
	Overlay0  string
	Surface2  string
	Surface1  string
	Surface0  string
	Base      string
	Mantle    string
	Crust     string
}

var builtinOrder = []string{
	"catppuccin-mocha",
	"catppuccin-macchiato",
	"catppuccin-frappe",
	"tokyo-night",
	"dracula",
	"gruvbox-dark",
	"nord",
	"rose-pine",
	"one-dark",
	"solarized-dark",
	"flexoki-dark",
	"monokai",
}

var builtins = map[string]Palette{
	"catppuccin-mocha": {
		Name:      "catppuccin-mocha",
		Rosewater: "#f5e0dc", Flamingo: "#f2cdcd", Pink: "#f5c2e7", Mauve: "#cba6f7",
		Red: "#f38ba8", Maroon: "#eba0ac", Peach: "#fab387", Yellow: "#f9e2af",
		Green: "#a6e3a1", Teal: "#94e2d5", Sky: "#89dceb", Sapphire: "#74c7ec",
		Blue: "#89b4fa", Lavender: "#b4befe",
		Text: "#cdd6f4", Subtext1: "#bac2de", Subtext0: "#a6adc8",
		Overlay1: "#7f849c", Overlay0: "#6c7086",
		Surface2: "#585b70", Surface1: "#45475a", Surface0: "#313244",
		Base: "#1e1e2e", Mantle: "#181825", Crust: "#11111b",
	},
	"catppuccin-macchiato": {
		Name:      "catppuccin-macchiato",
		Rosewater: "#f4dbd6", Flamingo: "#f0c6c6", Pink: "#f5bde6", Mauve: "#c6a0f6",
		Red: "#ed8796", Maroon: "#ee99a0", Peach: "#f5a97f", Yellow: "#eed49f",
		Green: "#a6da95", Teal: "#8bd5ca", Sky: "#91d7e3", Sapphire: "#7dc4e4",
		Blue: "#8aadf4", Lavender: "#b7bdf8",
		Text: "#cad3f5", Subtext1: "#b8c0e0", Subtext0: "#a5adcb",
		Overlay1: "#8087a2", Overlay0: "#6e738d",
		Surface2: "#5b6078", Surface1: "#494d64", Surface0: "#363a4f",
		Base: "#24273a", Mantle: "#1e2030", Crust: "#181926",
	},
	"catppuccin-frappe": {
		Name:      "catppuccin-frappe",
		Rosewater: "#f2d5cf", Flamingo: "#eebebe", Pink: "#f4b8e4", Mauve: "#ca9ee6",
		Red: "#e78284", Maroon: "#ea999c", Peach: "#ef9f76", Yellow: "#e5c890",
		Green: "#a6d189", Teal: "#81c8be", Sky: "#99d1db", Sapphire: "#85c1dc",
		Blue: "#8caaee", Lavender: "#babbf1",
		Text: "#c6d0f5", Subtext1: "#b5bfe2", Subtext0: "#a5adce",
		Overlay1: "#838ba7", Overlay0: "#737994",
		Surface2: "#626880", Surface1: "#51576d", Surface0: "#414559",
		Base: "#303446", Mantle: "#292c3c", Crust: "#232634",
	},
	"tokyo-night": {
		Name:      "tokyo-night",
		Rosewater: "#f7768e", Flamingo: "#ff9e64", Pink: "#bb9af7", Mauve: "#9d7cd8",
		Red: "#f7768e", Maroon: "#db4b4b", Peach: "#ff9e64", Yellow: "#e0af68",
		Green: "#9ece6a", Teal: "#1abc9c", Sky: "#7dcfff", Sapphire: "#2ac3de",
		Blue: "#7aa2f7", Lavender: "#b4f9f8",
		Text: "#c0caf5", Subtext1: "#a9b1d6", Subtext0: "#9aa5ce",
		Overlay1: "#787c99", Overlay0: "#565f89",
		Surface2: "#414868", Surface1: "#343b58", Surface0: "#292e42",
		Base: "#1a1b26", Mantle: "#16161e", Crust: "#13131a",
	},
	"dracula": {
		Name:      "dracula",
		Rosewater: "#ff79c6", Flamingo: "#ff92d0", Pink: "#ff79c6", Mauve: "#bd93f9",
		Red: "#ff5555", Maroon: "#ff6e6e", Peach: "#ffb86c", Yellow: "#f1fa8c",
		Green: "#50fa7b", Teal: "#8be9fd", Sky: "#8be9fd", Sapphire: "#69d2e7",
		Blue: "#6272a4", Lavender: "#bd93f9",
		Text: "#f8f8f2", Subtext1: "#e2e2dc", Subtext0: "#bfbfbf",
		Overlay1: "#8f98b8", Overlay0: "#6272a4",
		Surface2: "#54576d", Surface1: "#44475a", Surface0: "#343746",
		Base: "#282a36", Mantle: "#21222c", Crust: "#191a21",
	},
	"gruvbox-dark": {
		Name:      "gruvbox-dark",
		Rosewater: "#f2e5bc", Flamingo: "#fb4934", Pink: "#d3869b", Mauve: "#d3869b",
		Red: "#fb4934", Maroon: "#cc241d", Peach: "#fe8019", Yellow: "#fabd2f",
		Green: "#b8bb26", Teal: "#8ec07c", Sky: "#83a598", Sapphire: "#689d6a",
		Blue: "#83a598", Lavender: "#d3869b",
		Text: "#ebdbb2", Subtext1: "#d5c4a1", Subtext0: "#bdae93",
		Overlay1: "#a89984", Overlay0: "#928374",
		Surface2: "#665c54", Surface1: "#504945", Surface0: "#3c3836",
		Base: "#282828", Mantle: "#1d2021", Crust: "#141617",
	},
	"nord": {
		Name:      "nord",
		Rosewater: "#d8dee9", Flamingo: "#d08770", Pink: "#b48ead", Mauve: "#b48ead",
		Red: "#bf616a", Maroon: "#bf616a", Peach: "#d08770", Yellow: "#ebcb8b",
		Green: "#a3be8c", Teal: "#8fbcbb", Sky: "#88c0d0", Sapphire: "#81a1c1",
		Blue: "#88c0d0", Lavender: "#81a1c1",
		Text: "#eceff4", Subtext1: "#e5e9f0", Subtext0: "#d8dee9",
		Overlay1: "#7b88a1", Overlay0: "#616e88",
		Surface2: "#4c566a", Surface1: "#434c5e", Surface0: "#3b4252",
		Base: "#2e3440", Mantle: "#272c36", Crust: "#20242d",
	},
	"rose-pine": {
		Name:      "rose-pine",
		Rosewater: "#ebbcba", Flamingo: "#ebbcba", Pink: "#eb6f92", Mauve: "#c4a7e7",
		Red: "#eb6f92", Maroon: "#eb6f92", Peach: "#f6c177", Yellow: "#f6c177",
		Green: "#9ccfd8", Teal: "#9ccfd8", Sky: "#9ccfd8", Sapphire: "#31748f",
		Blue: "#31748f", Lavender: "#c4a7e7",
		Text: "#e0def4", Subtext1: "#c7c4df", Subtext0: "#908caa",
		Overlay1: "#7d7997", Overlay0: "#6e6a86",
		Surface2: "#524f67", Surface1: "#403d52", Surface0: "#26233a",
		Base: "#191724", Mantle: "#1f1d2e", Crust: "#14121d",
	},
	"one-dark": {
		Name:      "one-dark",
		Rosewater: "#e06c75", Flamingo: "#be5046", Pink: "#c678dd", Mauve: "#c678dd",
		Red: "#e06c75", Maroon: "#be5046", Peach: "#d19a66", Yellow: "#e5c07b",
		Green: "#98c379", Teal: "#56b6c2", Sky: "#56b6c2", Sapphire: "#61afef",
		Blue: "#61afef", Lavender: "#c678dd",
		Text: "#abb2bf", Subtext1: "#9da5b4", Subtext0: "#828997",
		Overlay1: "#6b727f", Overlay0: "#5c6370",
		Surface2: "#4b5263", Surface1: "#3e4451", Surface0: "#313640",
		Base: "#282c34", Mantle: "#21252b", Crust: "#1b1f24",
	},
	"solarized-dark": {
		Name:      "solarized-dark",
		Rosewater: "#eee8d5", Flamingo: "#cb4b16", Pink: "#d33682", Mauve: "#6c71c4",
		Red: "#dc322f", Maroon: "#cb4b16", Peach: "#cb4b16", Yellow: "#b58900",
		Green: "#859900", Teal: "#2aa198", Sky: "#2aa198", Sapphire: "#268bd2",
		Blue: "#268bd2", Lavender: "#6c71c4",
		Text: "#93a1a1", Subtext1: "#839496", Subtext0: "#657b83",
		Overlay1: "#586e75", Overlay0: "#586e75",
		Surface2: "#2a4a55", Surface1: "#14424e", Surface0: "#073642",
		Base: "#002b36", Mantle: "#00232c", Crust: "#001b22",
	},
	"flexoki-dark": {
		Name:      "flexoki-dark",
		Rosewater: "#cecdc3", Flamingo: "#da702c", Pink: "#ce5d97", Mauve: "#8b7ec8",
		Red: "#d14d41", Maroon: "#af3029", Peach: "#da702c", Yellow: "#d0a215",
		Green: "#879a39", Teal: "#3aa99f", Sky: "#4385be", Sapphire: "#4385be",
		Blue: "#4385be", Lavender: "#8b7ec8",
		Text: "#cecdc3", Subtext1: "#b7b5ac", Subtext0: "#878580",
		Overlay1: "#6f6e69", Overlay0: "#575653",
		Surface2: "#403e3c", Surface1: "#343331", Surface0: "#282726",
		Base: "#100f0f", Mantle: "#1c1b1a", Crust: "#0a0909",
	},
	"monokai": {
		Name:      "monokai",
		Rosewater: "#f8f8f2", Flamingo: "#fd971f", Pink: "#f92672", Mauve: "#ae81ff",
		Red: "#f92672", Maroon: "#f92672", Peach: "#fd971f", Yellow: "#e6db74",
		Green: "#a6e22e", Teal: "#66d9ef", Sky: "#66d9ef", Sapphire: "#66d9ef",
		Blue: "#66d9ef", Lavender: "#ae81ff",
		Text: "#f8f8f2", Subtext1: "#d8d8d2", Subtext0: "#a6a69e",
		Overlay1: "#75715e", Overlay0: "#75715e",
		Surface2: "#5a584e", Surface1: "#49483e", Surface0: "#383830",
		Base: "#272822", Mantle: "#1e1f1c", Crust: "#171814",
	},
}

var aliases = map[string]string{
	"auto":      "catppuccin-mocha",
	"mocha":     "catppuccin-mocha",
	"macchiato": "catppuccin-macchiato",
	"frappe":    "catppuccin-frappe",
	"gruvbox":   "gruvbox-dark",
	"solarized": "solarized-dark",
	"flexoki":   "flexoki-dark",
}

// Names returns all built-in skin names in display order.
func Names() []string {
	out := make([]string, len(builtinOrder))
	copy(out, builtinOrder)
	return out
}

// Resolve returns the named skin (defaulting to catppuccin-mocha) with any hex overrides applied.
func Resolve(name string, overrides map[string]string) Palette {
	key := strings.ToLower(strings.TrimSpace(name))
	if canonical, ok := aliases[key]; ok {
		key = canonical
	}
	p, ok := builtins[key]
	if !ok {
		p = builtins["catppuccin-mocha"]
	}
	for k, v := range overrides {
		switch k {
		case "rosewater":
			p.Rosewater = v
		case "flamingo":
			p.Flamingo = v
		case "pink":
			p.Pink = v
		case "mauve":
			p.Mauve = v
		case "red":
			p.Red = v
		case "maroon":
			p.Maroon = v
		case "peach":
			p.Peach = v
		case "yellow":
			p.Yellow = v
		case "green":
			p.Green = v
		case "teal":
			p.Teal = v
		case "sky":
			p.Sky = v
		case "sapphire":
			p.Sapphire = v
		case "blue":
			p.Blue = v
		case "lavender":
			p.Lavender = v
		case "text":
			p.Text = v
		case "subtext1":
			p.Subtext1 = v
		case "subtext0":
			p.Subtext0 = v
		case "overlay1":
			p.Overlay1 = v
		case "overlay0":
			p.Overlay0 = v
		case "surface2":
			p.Surface2 = v
		case "surface1":
			p.Surface1 = v
		case "surface0":
			p.Surface0 = v
		case "base":
			p.Base = v
		case "mantle":
			p.Mantle = v
		case "crust":
			p.Crust = v
		}
	}
	return p
}
