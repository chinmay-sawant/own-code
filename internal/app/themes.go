package app

import (
	"fmt"
	"strings"
)

type theme struct {
	ID, Name, Description                                                string
	Background, Panel, Panel2, Panel3, Line, Text, Muted, Dim, Accent    string
	Keyword, Type, Function, String, Number, Comment, Operator, Variable string
	Selection                                                            string
}

func themeCatalog() []theme {
	return []theme{
		{"midnight", "Midnight", "The original Code Review dark theme", "#0e111a", "#0c0e14", "#10131b", "#151924", "#262d3a", "#d7dce8", "#a0aabc", "#788397", "#7aa2f7", "#c792ea", "#ffcb6b", "#82aaff", "#c3e88d", "#f78c6c", "#8490a5", "#89ddff", "#f07178", "#334c79"},
		{"dracula", "Dracula Night", "Purple and pink on charcoal", "#282a36", "#21222c", "#282a36", "#343746", "#454858", "#f8f8f2", "#c1c5d4", "#9aa3bd", "#bd93f9", "#ff79c6", "#8be9fd", "#50fa7b", "#f1fa8c", "#bd93f9", "#9ba6c3", "#ff79c6", "#ffb86c", "#555b78"},
		{"light", "Light", "A clean, familiar light editor", "#ffffff", "#f3f3f3", "#eaeaea", "#dedede", "#c5c5c5", "#242424", "#505050", "#626262", "#005fb8", "#af00db", "#267f99", "#795e26", "#a31515", "#098658", "#477a48", "#333333", "#001080", "#add6ff"},
		{"solarized", "Solarized Light", "Warm paper with restrained color", "#fdf6e3", "#eee8d5", "#f5efdd", "#e5dec9", "#c8c0ab", "#344f56", "#526b70", "#637a7c", "#006da3", "#6c3fa3", "#9a6a00", "#006da3", "#557b00", "#a33a22", "#647b73", "#007f82", "#b22b54", "#c6dce0"},
		{"nord", "Nord", "Cool slate and muted frost", "#242933", "#2e3440", "#343c4a", "#3b4555", "#4c566a", "#eceff4", "#c0c9d8", "#9caac0", "#88c0d0", "#b48ead", "#8fbcbb", "#88c0d0", "#a3be8c", "#d08770", "#a2aec2", "#81a1c1", "#bf8b8b", "#465d75"},
		{"contrast", "High Contrast", "Bright text and strong boundaries", "#000000", "#101010", "#171717", "#252525", "#858585", "#ffffff", "#eeeeee", "#bdbdbd", "#75caff", "#ff9dff", "#ffdf75", "#75caff", "#a5f79a", "#ffba86", "#bdbdbd", "#a6eaff", "#ff9a9a", "#24598a"},
		{"glass", "Liquid Glass", "Layered slate chrome with cool glass highlights", "#0b111b", "#101824", "#172230", "#202d3d", "rgba(230,241,255,0.16)", "#eff4fb", "#b7c3d3", "#8794a7", "#76baff", "#c4a2ff", "#78c7f0", "#70d5a6", "#f0a57b", "#f1ca75", "#95a2b4", "#9ab6ff", "#e2ecfb", "rgba(118,186,255,0.22)"},
		{"glass-light", "Liquid Glass Light", "Clear chrome over a cool neutral canvas", "#f2f5f9", "#ffffff", "#eef2f7", "#e5ebf3", "rgba(31,55,86,0.14)", "#1c2737", "#536276", "#5c6b80", "#0a84ff", "#a34479", "#1267b2", "#167346", "#96501e", "#805a13", "#77869a", "#365f9a", "#17263b", "rgba(10,132,255,0.18)"},
		{"ember", "Ember", "A warm, retro charcoal-brown editor lit by gruvbox orange", "#241b14", "#1e1712", "#2b231c", "#342b23", "#463a2e", "#ecdfc9", "#b3a48d", "#96877a", "#fe8019", "#fe8019", "#fabd2f", "#8fb9de", "#b8bb26", "#d3869b", "#928374", "#74c3ae", "#f5e9d2", "rgba(254,128,25,0.22)"},
		{"ember-light", "Ember Light", "Warm parchment and burnt orange, the light twin of Ember", "#f8efdd", "#eee2cd", "#e5d8c1", "#d9cbb2", "#c4b49c", "#3a2f23", "#66594a", "#5f5343", "#af3a03", "#af3a03", "#8a5f00", "#356a78", "#5f5f06", "#8f3f71", "#6f6254", "#34694c", "#2e251d", "rgba(175,58,3,0.16)"},
		{"mono", "Mono", "Quiet neutral greys with a few muted hues", "#161616", "#121212", "#1a1a1a", "#232323", "#303030", "#d4d4d4", "#a6a6a6", "#8a8a8a", "#9fb4c9", "#9fb4c9", "#c4c4c4", "#ececec", "#a8bd9a", "#c9b08a", "#858585", "#a6a6a6", "#d4d4d4", "#384654"},
		{"mono-light", "Mono Light", "Off-white and ink, the light twin of Mono", "#fbfbfa", "#f2f2f0", "#ececea", "#e2e2df", "#d2d2ce", "#262626", "#525252", "#636363", "#3d5a75", "#3d5a75", "#4a4a4a", "#0d0d0d", "#46602f", "#7a561c", "#6b6b68", "#525252", "#262626", "#cbd8e5"},
		{"tide", "Tide", "Deep sea teal with aqua, sand and coral", "#0f1d22", "#0b171b", "#132429", "#1a2e34", "#27424a", "#d8e6e3", "#9db5b3", "#84a09f", "#4fd1c5", "#4fd1c5", "#f2cc8f", "#82b8f0", "#a7d98b", "#f29e7e", "#7e999c", "#8fd9e8", "#eef6f3", "rgba(79,209,197,0.22)"},
		{"tide-light", "Tide Light", "Sea mist and deep teal, the light twin of Tide", "#f3f8f6", "#e6f0ed", "#dde9e6", "#d1e0dd", "#b7ccc8", "#1f3437", "#466063", "#526a6e", "#006b66", "#006b66", "#7a5300", "#1f5f99", "#37661d", "#9d3f24", "#566c6f", "#1f6473", "#14282b", "rgba(0,107,102,0.16)"},
	}
}

type themeRow struct {
	ID, Name, Description string
	Active                bool
	// Preview colors: the theme's own background, three syntax colors, text.
	Bg, Keyword, Function, String, Text string
	// Slot is "Light" or "Dark" while match-OS is on and this theme is the one
	// used for that scheme.
	Slot string
}

func (a *App) themeModeValue() string {
	if a.themeOS {
		return themeModeOS
	}

	return ""
}

func validTheme(id string) string {
	for _, t := range themeCatalog() {
		if t.ID == id {
			return id
		}
	}
	return "midnight"
}

func (a *App) themeRows() []themeRow {
	rows := make([]themeRow, 0, len(themeCatalog()))
	for _, t := range themeCatalog() {
		row := themeRow{ID: t.ID, Name: t.Name, Description: t.Description, Active: t.ID == validTheme(a.theme),
			Bg: t.Background, Keyword: t.Keyword, Function: t.Function, String: t.String, Text: t.Text}
		if a.themeOS {
			switch t.ID {
			case a.themeSlot(false):
				row.Slot = "Light"
			case a.themeSlot(true):
				row.Slot = "Dark"
			}
		}

		rows = append(rows, row)
	}
	return rows
}

func themeCSS(id string) string {
	id = validTheme(id)
	for _, t := range themeCatalog() {
		if t.ID != id {
			continue
		}
		semantic := "--green:#3ddc84; --red:#f0606a; --amber:#f0b75a; --purple:#c792ea;"
		if id == "mono" {
			semantic = "--green:#8fbf8f; --red:#dd8a86; --amber:#d2ac6a; --purple:#b3a3c2;" +
				washCSS("143,191,143", "221,138,134", "210,172,106", "159,180,201", false)
		}
		if id == "mono-light" {
			semantic = "--green:#2f6b3a; --red:#a83a38; --amber:#7d5800; --purple:#6a4a80;" +
				washCSS("47,107,58", "168,58,56", "125,88,0", "61,90,117", true)
		}
		if id == "tide" {
			semantic = "--green:#72d69a; --red:#f47a7a; --amber:#f2c063; --purple:#c3a6e8;" +
				washCSS("114,214,154", "244,122,122", "242,192,99", "79,209,197", false)
		}
		if id == "tide-light" {
			semantic = "--green:#1d7044; --red:#b0343c; --amber:#7d5600; --purple:#6d4590;" +
				washCSS("29,112,68", "176,52,60", "125,86,0", "0,107,102", true)
		}
		if id == "light" || id == "solarized" {
			semantic = "--green:#176b35; --red:#b32930; --amber:#865400; --purple:#733d96;"
		}
		if id == "nord" {
			semantic = `--green:#a3be8c; --red:#e48a91; --amber:#ebcb8b; --purple:#b48ead;
			--accent-soft:rgba(136,192,208,0.14); --green-bg:rgba(163,190,140,0.10);
			--green-word:rgba(163,190,140,0.27); --green-active:rgba(163,190,140,0.18);
			--green-gutter:rgba(163,190,140,0.08); --red-bg:rgba(191,97,106,0.10);
			--red-word:rgba(191,97,106,0.27); --red-active:rgba(191,97,106,0.18);
			--red-gutter:rgba(191,97,106,0.08); --amber-soft:rgba(235,203,139,0.12);`
		}
		if id == "glass" {
			semantic = `--green:#70d5a6; --red:#ef7d89; --amber:#e8bd69; --purple:#c4a2ff;
			--accent-soft:rgba(118,186,255,0.14); --green-bg:rgba(112,213,166,0.10);
			--green-word:rgba(112,213,166,0.25); --green-active:rgba(112,213,166,0.17);
			--green-gutter:rgba(112,213,166,0.08); --red-bg:rgba(239,125,137,0.10);
			--red-word:rgba(239,125,137,0.25); --red-active:rgba(239,125,137,0.17);
			--red-gutter:rgba(239,125,137,0.08); --amber-soft:rgba(232,189,105,0.12);`
		}
		if id == "glass-light" {
			semantic = `--green:#167346; --red:#a83445; --amber:#805a13; --purple:#8a4c98;
			--accent-soft:rgba(10,132,255,0.12); --green-bg:rgba(22,115,70,0.08);
			--green-word:rgba(22,115,70,0.20); --green-active:rgba(22,115,70,0.14);
			--green-gutter:rgba(22,115,70,0.07); --red-bg:rgba(168,52,69,0.08);
			--red-word:rgba(168,52,69,0.20); --red-active:rgba(168,52,69,0.14);
			--red-gutter:rgba(168,52,69,0.07); --amber-soft:rgba(128,90,19,0.10);`
		}
		if id == "ember" {
			semantic = `--green:#6fd287; --red:#fb4934; --amber:#ffc14d; --purple:#c89ade;
			--accent-soft:rgba(254,128,25,0.13); --green-bg:rgba(111,210,135,0.10);
			--green-word:rgba(111,210,135,0.25); --green-active:rgba(111,210,135,0.17);
			--green-gutter:rgba(111,210,135,0.08); --red-bg:rgba(251,73,52,0.10);
			--red-word:rgba(251,73,52,0.25); --red-active:rgba(251,73,52,0.17);
			--red-gutter:rgba(251,73,52,0.08); --amber-soft:rgba(255,193,77,0.12);`
		}
		if id == "ember-light" {
			semantic = `--green:#1f7a38; --red:#b03a30; --amber:#805400; --purple:#733d7e;
			--accent-soft:rgba(175,58,3,0.10); --green-bg:rgba(31,122,56,0.08);
			--green-word:rgba(31,122,56,0.20); --green-active:rgba(31,122,56,0.14);
			--green-gutter:rgba(31,122,56,0.07); --red-bg:rgba(176,58,48,0.08);
			--red-word:rgba(176,58,48,0.20); --red-active:rgba(176,58,48,0.14);
			--red-gutter:rgba(176,58,48,0.07); --amber-soft:rgba(128,84,0,0.10);`
		}
		icons := ""
		if id == "light" || id == "solarized" || id == "glass-light" || id == "mono-light" || id == "tide-light" {
			icons = `
.commit-tip-float, .inline-card { box-shadow:none !important; }
.lang-go { background:#d5eef2 !important; color:#075c70 !important; }
.lang-python { background:#f5e9c8 !important; color:#715300 !important; }
.lang-javascript { background:#f5edc3 !important; color:#675500 !important; }
.lang-markdown { background:#dce8f8 !important; color:#24578f !important; }
.lang-css { background:#eae0f7 !important; color:#663994 !important; }
.lang-json { background:#f7e7ce !important; color:#795000 !important; }
.lang-html { background:#fae0d9 !important; color:#9b3c25 !important; }
.lang-yaml { background:#d8efe8 !important; color:#146451 !important; }
.lang-shell { background:#e5eed9 !important; color:#466420 !important; }
.lang-plain { background:#e4e7eb !important; color:#485464 !important; }
.lang-image { background:#fde3ee !important; color:#8a3a5a !important; }` + lightIconCSS() + `
.t-code { background-color:rgba(0,0,0,0.07) !important; }`
		}
		if id == "ember-light" {
			icons = `
.commit-tip-float, .inline-card { box-shadow:none !important; }
.lang-go { background:#d8eaea !important; color:#075c63 !important; }
.lang-python { background:#f2e4bb !important; color:#6b5200 !important; }
.lang-javascript { background:#f4ecbc !important; color:#635200 !important; }
.lang-markdown { background:#dfe6f2 !important; color:#244a7d !important; }
.lang-css { background:#ece0ee !important; color:#5c3468 !important; }
.lang-json { background:#f5e2c6 !important; color:#6e4a08 !important; }
.lang-html { background:#f6dcd0 !important; color:#8d3a1e !important; }
.lang-yaml { background:#dcecdf !important; color:#1e5c38 !important; }
.lang-shell { background:#e8ebcf !important; color:#495a12 !important; }
.lang-plain { background:#e9dfcd !important; color:#5a4c3c !important; }
.lang-image { background:#f5dde4 !important; color:#7c3a50 !important; }` + lightIconCSS() + `
.t-code { background-color:rgba(58,44,24,0.10) !important; }`
		}
		glass := ""
		if id == "glass" || id == "glass-light" {
			glass = glassCSS(id) + glassSurfaceCSS(id) + glassTokenCSS(id)
		}
		thumb := thumbColorFor(id)
		return fmt.Sprintf(`:root { %s --bg:%s !important; --panel:%s !important; --panel-2:%s !important; --panel-3:%s !important; --line:%s !important; --line-soft:%s !important; --text:%s !important; --muted:%s !important; --dim:%s !important; --icon:%s !important; --icon-strong:%s !important; --accent:%s !important; --accent-strong:%s !important; --thumb:%s !important; --syntax-keyword:%s !important; --syntax-type:%s !important; --syntax-function:%s !important; --syntax-string:%s !important; --syntax-number:%s !important; --syntax-comment:%s !important; --syntax-operator:%s !important; --syntax-variable:%s !important; --selection:%s !important; }`, semantic, t.Background, t.Panel, t.Panel2, t.Panel3, lineFor(id, t.Line), lineSoftFor(id, t.Line), t.Text, t.Muted, t.Dim, t.Muted, t.Muted, t.Accent, accentStrongFor(id), thumb, t.Keyword, t.Type, t.Function, t.String, t.Number, t.Comment, t.Operator, t.Variable, t.Selection) + icons + glass + termCSS(id)
	}
	return ""
}

// thumbColorFor returns the thumb hex for one theme; themeCSS paints the
// CSS side via --thumb and templates bake the same hex into inline SVG
// fills (the SVG rasterizer resolves neither currentColor nor var()).
func thumbColorFor(id string) string {
	switch id {
	case "dracula":
		return "#cdd2e0"
	case "light":
		return "#9d9d9d"
	case "solarized":
		return "#b9b19e"
	case "nord":
		return "#d8dee9"
	case "contrast":
		return "#d9d9d9"
	case "glass":
		return "#cfe0f2"
	case "glass-light":
		return "#8fa8c0"
	case "ember":
		return "#d3c6b2"
	case "ember-light":
		return "#a5947c"
	case "mono":
		return "#c4c4c4"
	case "mono-light":
		return "#9a9a97"
	case "tide":
		return "#c3d8d6"
	case "tide-light":
		return "#8aa5a2"
	default: // midnight
		return "#c5c9d1"
	}
}

// panelColorFor returns the theme's panel-2 hex for inline SVG fills (the
// hollow commit-graph node sits on panel-2).
func panelColorFor(id string) string {
	for _, t := range themeCatalog() {
		if t.ID == id {
			return t.Panel2
		}
	}
	return "#10131b" // midnight panel-2
}

// accentStrongFor is the accent's own hue at icon/ring strength: washes
// behind borders, focus rings, and active accents that need more presence
// than --accent-soft. Light themes keep a lower alpha so the wash stays
// legible on pale panels; dark themes get a glow-like wash.
func accentStrongFor(id string) string {
	switch id {
	case "dracula":
		return "rgba(189,147,249,0.45)"
	case "light":
		return "rgba(0,95,184,0.30)"
	case "solarized":
		return "rgba(0,109,163,0.30)"
	case "nord":
		return "rgba(136,192,208,0.40)"
	case "contrast":
		return "rgba(117,202,255,0.45)"
	case "glass":
		return "rgba(118,186,255,0.36)"
	case "glass-light":
		return "rgba(10,132,255,0.28)"
	case "ember":
		return "rgba(254,128,25,0.38)"
	case "ember-light":
		return "rgba(175,58,3,0.30)"
	case "mono":
		return "rgba(159,180,201,0.36)"
	case "mono-light":
		return "rgba(61,90,117,0.28)"
	case "tide":
		return "rgba(79,209,197,0.38)"
	case "tide-light":
		return "rgba(0,107,102,0.30)"
	default: // midnight
		return "rgba(122,162,247,0.40)"
	}
}

// glassCSS uses OwnFrame's backdrop blur and edge refraction for glass surfaces.
//
// background-origin:border-box makes each gradient one tile. With the default
// padding-box origin it repeats under the border, and blinkless decodes and
// re-encodes a PNG for every cropped edge tile on every layout (#47).
func glassCSS(id string) string {
	if id == "glass" {
		return `
.palette, .settings-panel, .confirm-panel, .inline-card, .commit-tip-float { background-color:rgba(18,27,42,0.15) !important; background-image:linear-gradient(180deg, rgba(255,255,255,0.13), rgba(255,255,255,0.018) 42%, rgba(118,186,255,0.03)) !important; backdrop-filter:blur(34px) saturate(1.35) refract(8px) !important; border-color:#334055 !important; border-radius:16px !important; }
.palette-back, .confirm-backdrop { background-color:rgba(3,8,16,0.26) !important; }
#settings-layer .palette-back { background-color:rgba(3,8,16,0.02) !important; backdrop-filter:blur(6px) saturate(1) !important; }
.sidebar, .tabstrip { background-color:rgba(16,23,35,0.78) !important; background-image:linear-gradient(180deg, rgba(255,255,255,0.05), rgba(255,255,255,0.01)) !important; border-color:#334055 !important; }
.sidebar .side-hsplit { background-color:rgba(23,32,47,0.72) !important; border-color:transparent !important; backdrop-filter:none !important; }
.sidebar .side-hsplit .hsplit-grip { color:transparent !important; }
.sidebar .side-hsplit:hover .hsplit-grip, .sidebar .side-hsplit:focus-visible .hsplit-grip { color:rgba(118,186,255,0.8) !important; }
.titlebar, .statusbar { background-color:rgba(14,20,31,0.82) !important; background-image:linear-gradient(180deg, rgba(255,255,255,0.05), rgba(255,255,255,0.01)) !important; border-color:#334055 !important; }
.settings-header { background-color:rgba(255,255,255,0.02) !important; background-image:linear-gradient(108deg, rgba(255,255,255,0.07), rgba(255,255,255,0.01) 48%, rgba(118,186,255,0.035)) !important; }
.settings-nav { background-color:rgba(14,23,37,0.20) !important; background-image:linear-gradient(148deg, rgba(255,255,255,0.04), rgba(255,255,255,0.008) 58%, rgba(118,186,255,0.025)) !important; border-right-color:#2a3445 !important; }
.settings-content { background-color:rgba(16,25,38,0.045) !important; background-image:linear-gradient(128deg, rgba(255,255,255,0.025), rgba(255,255,255,0) 34%, rgba(255,255,255,0) 70%, rgba(118,186,255,0.05)) !important; }
.btn.nav.on, .settings-nav-item.settings-nav-active { background-color:rgba(118,186,255,0.12) !important; background-image:linear-gradient(115deg, rgba(255,255,255,0.08), rgba(118,186,255,0.06)) !important; border-color:#3a4a62 !important; }
.settings-theme { background-color:rgba(25,36,51,0.06) !important; background-image:linear-gradient(118deg, rgba(255,255,255,0.07), rgba(255,255,255,0.025) 55%, rgba(118,186,255,0.06)) !important; border-color:#2a3445 !important; border-radius:12px !important; }
.settings-theme.selected { background-color:rgba(38,61,85,0.14) !important; background-image:linear-gradient(118deg, rgba(255,255,255,0.12), rgba(255,255,255,0.035) 48%, rgba(118,186,255,0.12)) !important; border-color:#31597f !important; }
.settings-area { background-color:rgba(25,36,51,0.09) !important; background-image:linear-gradient(125deg, rgba(255,255,255,0.04), rgba(255,255,255,0.01) 54%, rgba(118,186,255,0.02)) !important; border-color:#2a3445 !important; }
.btn:not(.primary):not(.settings-quiet):not(.nav), .settings-btn:not(.primary) { background-color:rgba(25,36,51,0.09) !important; background-image:linear-gradient(145deg, rgba(255,255,255,0.06), rgba(255,255,255,0.01) 62%, rgba(118,186,255,0.025)) !important; border-color:#2a3445 !important; }
.set-toggle:hover, .set-toggle:focus-visible, .btn.toggle:hover, .btn.toggle:focus-visible, .settings-toggle:hover, .settings-toggle:focus-visible { background-color:rgba(118,186,255,0.08) !important; background-image:linear-gradient(115deg, rgba(255,255,255,0.06), rgba(118,186,255,0.04)) !important; }
.settings-theme.selected, .palette-row.on, .tab.on { border-color:#3d78ab !important; }
* { box-shadow:none !important; }
* { background-origin:border-box !important; }
.editor.focus { border-top:1px solid var(--line-soft) !important; }
.drawer-grip { background-color:var(--line-soft); }
.term-body.focus { outline:1px solid #3d78ab !important; outline-offset:-1px; }
.merge-actions.current { border-left:2px solid var(--red) !important; }`
	}
	return `
.palette, .settings-panel, .confirm-panel, .inline-card, .commit-tip-float { background-color:rgba(245,248,252,0.17) !important; background-image:linear-gradient(180deg, rgba(255,255,255,0.19), rgba(255,255,255,0.045) 42%, rgba(10,132,255,0.018)) !important; backdrop-filter:blur(34px) saturate(1.2) refract(8px) !important; border-color:#cdd5df !important; border-radius:16px !important; }
.palette-back, .confirm-backdrop { background-color:rgba(28,43,64,0.16) !important; }
#settings-layer .palette-back { background-color:rgba(28,43,64,0.015) !important; backdrop-filter:blur(6px) saturate(1) !important; }
.sidebar, .tabstrip { background-color:rgba(239,244,250,0.72) !important; background-image:linear-gradient(180deg, rgba(255,255,255,0.76), rgba(255,255,255,0.16)) !important; border-color:#c3ccd8 !important; }
.sidebar .side-hsplit { background-color:rgba(239,244,250,0.78) !important; border-color:transparent !important; backdrop-filter:none !important; }
.sidebar .side-hsplit .hsplit-grip { color:transparent !important; }
.sidebar .side-hsplit:hover .hsplit-grip, .sidebar .side-hsplit:focus-visible .hsplit-grip { color:rgba(10,132,255,0.8) !important; }
.titlebar, .statusbar { background-color:rgba(244,247,251,0.82) !important; background-image:linear-gradient(180deg, rgba(255,255,255,0.88), rgba(255,255,255,0.18)) !important; border-color:#c7d0db !important; }
.settings-header { background-color:rgba(255,255,255,0.025) !important; background-image:linear-gradient(108deg, rgba(255,255,255,0.23), rgba(255,255,255,0.055) 48%, rgba(10,132,255,0.035)) !important; }
.settings-nav { background-color:rgba(239,244,250,0.14) !important; background-image:linear-gradient(148deg, rgba(255,255,255,0.18), rgba(255,255,255,0.035) 58%, rgba(10,132,255,0.025)) !important; border-right-color:#d8dee7 !important; }
.settings-content { background-color:rgba(245,248,252,0.045) !important; background-image:linear-gradient(128deg, rgba(255,255,255,0.075), rgba(255,255,255,0) 34%, rgba(255,255,255,0) 70%, rgba(10,132,255,0.06)) !important; }
.btn.nav.on, .settings-nav-item.settings-nav-active { background-color:rgba(10,132,255,0.09) !important; background-image:linear-gradient(115deg, rgba(255,255,255,0.24), rgba(10,132,255,0.055)) !important; border-color:#c5d4e6 !important; }
.settings-theme { background-color:rgba(251,252,254,0.07) !important; background-image:linear-gradient(118deg, rgba(255,255,255,0.18), rgba(255,255,255,0.055) 55%, rgba(10,132,255,0.05)) !important; border-color:#d8dee7 !important; border-radius:12px !important; }
.settings-theme.selected { background-color:rgba(232,242,255,0.16) !important; background-image:linear-gradient(118deg, rgba(255,255,255,0.27), rgba(255,255,255,0.11) 48%, rgba(10,132,255,0.11)) !important; border-color:#8cc0f5 !important; }
.settings-area { background-color:rgba(245,248,252,0.09) !important; background-image:linear-gradient(125deg, rgba(255,255,255,0.15), rgba(255,255,255,0.035) 54%, rgba(10,132,255,0.025)) !important; border-color:#d5dbe4 !important; }
.btn:not(.primary):not(.settings-quiet):not(.nav), .settings-btn:not(.primary) { background-color:rgba(245,248,252,0.08) !important; background-image:linear-gradient(145deg, rgba(255,255,255,0.18), rgba(255,255,255,0.045) 62%, rgba(10,132,255,0.025)) !important; border-color:#d5dbe4 !important; }
.set-toggle:hover, .set-toggle:focus-visible, .btn.toggle:hover, .btn.toggle:focus-visible, .settings-toggle:hover, .settings-toggle:focus-visible { background-color:rgba(10,132,255,0.06) !important; background-image:linear-gradient(115deg, rgba(255,255,255,0.20), rgba(10,132,255,0.045)) !important; }
.settings-theme.selected, .palette-row.on, .tab.on { border-color:#69aef0 !important; }
* { box-shadow:none !important; }
* { background-origin:border-box !important; }
.editor.focus { border-top:1px solid var(--line-soft) !important; }
.drawer-grip { background-color:var(--line-soft); }
.term-body.focus { outline:1px solid #69aef0 !important; outline-offset:-1px; }
.merge-actions.current { border-left:2px solid var(--red) !important; }`
}

// termPalette is the terminal background plus the 16 ANSI colors for one
// app theme. Dark themes keep a dark terminal body; light themes use a
// light body with darkened ANSI colors so output stays readable.
type termPalette struct {
	bg     string
	colors [16]string
}

func termPaletteFor(id string) termPalette {
	switch id {
	case "dracula":
		return termPalette{"#282a36", [16]string{
			"#21222c", "#ff5555", "#50fa7b", "#f1fa8c",
			"#bd93f9", "#ff79c6", "#8be9fd", "#f8f8f2",
			"#6272a4", "#ff6e6e", "#69ff94", "#ffffa5",
			"#d6acff", "#ff92df", "#a4ffff", "#ffffff",
		}}
	case "light":
		return termPalette{"#f4f4f4", [16]string{
			"#1e1e1e", "#c50f1f", "#117743", "#7c4a03",
			"#005fb8", "#af00db", "#267f99", "#595959",
			"#717171", "#e51400", "#098658", "#9d6b00",
			"#0067c0", "#c000df", "#038387", "#1e1e1e",
		}}
	case "solarized":
		return termPalette{"#fdf6e3", [16]string{
			"#073642", "#dc322f", "#859900", "#b58900",
			"#268bd2", "#d33682", "#2aa198", "#657b83",
			"#839496", "#cb4b16", "#586e75", "#657b83",
			"#839496", "#6c71c4", "#93a1a1", "#002b36",
		}}
	case "nord":
		return termPalette{"#2e3440", [16]string{
			"#3b4252", "#bf616a", "#a3be8c", "#ebcb8b",
			"#81a1c1", "#b48ead", "#88c0d0", "#e5e9f0",
			"#4c566a", "#bf616a", "#a3be8c", "#ebcb8b",
			"#81a1c1", "#b48ead", "#8fbcbb", "#eceff4",
		}}
	case "contrast":
		return termPalette{"#000000", [16]string{
			"#000000", "#ff9a9a", "#a5f79a", "#ffdf75",
			"#75caff", "#ff9dff", "#a6eaff", "#ffffff",
			"#858585", "#ffb3b3", "#c4ffb8", "#fff3b3",
			"#a8dcff", "#ffc2ff", "#cdf4ff", "#ffffff",
		}}
	case "glass":
		return termPalette{"#0a1226", [16]string{
			"#060b1a", "#ff5f57", "#7dffc4", "#ffd60a",
			"#0a84ff", "#ff7ab2", "#64d2ff", "#c7d2e4",
			"#67779a", "#ff8a7a", "#a9ffc9", "#ffe45a",
			"#7ab8ff", "#d8a6ff", "#8ae9ff", "#f2f6ff",
		}}
	case "glass-light":
		return termPalette{"#e8eef6", [16]string{
			"#0a1930", "#c8102e", "#067c3a", "#7a5200",
			"#0a84ff", "#d7006d", "#0071e3", "#4a5c7a",
			"#7a8aa6", "#e51400", "#0a9b4a", "#a66c00",
			"#3b9bff", "#e04a9b", "#33b8ff", "#0a1930",
		}}
	case "ember":
		return termPalette{"#1a130e", [16]string{
			"#2b221a", "#fb4934", "#b8bb26", "#fabd2f",
			"#83a598", "#d3869b", "#8ec07c", "#ebdbb2",
			"#665c54", "#fb6a52", "#c9d24e", "#fed975",
			"#9dc4d4", "#e5aac4", "#b1e3d8", "#f7ecd9",
		}}
	case "ember-light":
		return termPalette{"#f0e4cd", [16]string{
			"#33291f", "#b03a30", "#1f7a38", "#8a5f00",
			"#356a78", "#8f3f71", "#34694c", "#6a5c4c",
			"#7d7162", "#c8483a", "#2e8a47", "#a57608",
			"#3f7a96", "#a34f88", "#3f8262", "#241b14",
		}}
	case "mono":
		return termPalette{"#101010", [16]string{
			"#1c1c1c", "#dd8a86", "#8fbf8f", "#d2ac6a",
			"#9fb4c9", "#b3a3c2", "#99bdbd", "#c9c9c9",
			"#5c5c5c", "#eaa19d", "#a8d1a8", "#e3c388",
			"#b9cbdc", "#c9bbd6", "#b4d3d3", "#f0f0f0",
		}}
	case "mono-light":
		return termPalette{"#f4f4f2", [16]string{
			"#262626", "#a83a38", "#2f6b3a", "#7d5800",
			"#3d5a75", "#6a4a80", "#2f6666", "#5c5c5c",
			"#6e6e6b", "#b8423f", "#37773f", "#8a6200",
			"#496b8a", "#7a5892", "#367474", "#0d0d0d",
		}}
	case "tide":
		return termPalette{"#0a1519", [16]string{
			"#16262b", "#f47a7a", "#72d69a", "#f2c063",
			"#82b8f0", "#c3a6e8", "#4fd1c5", "#c9dbd8",
			"#55737a", "#ff9494", "#93e6b3", "#ffd68a",
			"#a5cdfa", "#d7c0f5", "#7fe5db", "#f0f8f6",
		}}
	case "tide-light":
		return termPalette{"#eaf3f0", [16]string{
			"#1f3437", "#b0343c", "#1d7044", "#7d5600",
			"#1f5f99", "#6d4590", "#006b66", "#4d6467",
			"#60787b", "#c23f47", "#237d4d", "#8c6200",
			"#2a6fae", "#7c52a0", "#007a74", "#0d2023",
		}}
	default:
		return termPalette{"#080a10", [16]string{
			"#1b1f27", "#f07178", "#c3e88d", "#ffcb6b",
			"#82aaff", "#c792ea", "#89ddff", "#c5cad6",
			"#4a5262", "#ff8b92", "#b9f18d", "#ffe0a3",
			"#9ab8ff", "#d7b4ff", "#b6f2ff", "#f7f9ff",
		}}
	}
}

// termCSS layers the terminal palette after the theme so it wins over the
// base defaults without touching the catalog above.
func termCSS(id string) string {
	p := termPaletteFor(id)

	var b strings.Builder
	b.WriteString(":root { --term-bg:" + p.bg + " !important;")

	for i, c := range p.colors {
		fmt.Fprintf(&b, " --term%d:%s !important;", i, c)
	}

	b.WriteString(" }")

	return b.String()
}

// washCSS derives the accent, diff and amber washes from a theme's own
// semantic colors, each "r,g,b". Light themes use lower alphas.
func washCSS(green, red, amber, accent string, light bool) string {
	soft, bg, word, active, gutter := "0.13", "0.10", "0.25", "0.17", "0.08"
	if light {
		soft, bg, word, active, gutter = "0.10", "0.08", "0.20", "0.14", "0.07"
	}

	rgba := func(rgb, a string) string { return "rgba(" + rgb + "," + a + ")" }

	return fmt.Sprintf(" --accent-soft:%s; --amber-soft:%s; --green-bg:%s; --green-word:%s; --green-active:%s; --green-gutter:%s; --red-bg:%s; --red-word:%s; --red-active:%s; --red-gutter:%s;",
		rgba(accent, soft), rgba(amber, soft), rgba(green, bg), rgba(green, word), rgba(green, active), rgba(green, gutter),
		rgba(red, bg), rgba(red, word), rgba(red, active), rgba(red, gutter))
}

// glassSkin holds the per-theme literals the shared glass surface rules use.
// Values mirror the main glassCSS blocks so every surface reads as one glass.
type glassSkin struct {
	float    string // translucent floating panel fill
	floatImg string // edge highlight gradient for floating panels
	edge     string // floating panel border
	dock     string // docked panel fill (sidebar family)
	dockImg  string
	dockEdge string
	field    string // inset input fill
	btn      string // button fill
	btnImg   string
	btnEdge  string
	scrim    string
	// red/green/amber are the theme semantic colors as "r,g,b" for tints.
	red, green, amber string
}

func glassSkinFor(id string) glassSkin {
	if id == "glass" {
		return glassSkin{
			float: "rgba(18,27,42,0.15)", floatImg: "linear-gradient(180deg, rgba(255,255,255,0.13), rgba(255,255,255,0.018) 42%, rgba(118,186,255,0.03))",
			edge: "#334055", dock: "rgba(16,23,35,0.78)",
			dockImg:  "linear-gradient(180deg, rgba(255,255,255,0.05), rgba(255,255,255,0.01))",
			dockEdge: "#334055", field: "rgba(6,11,20,0.34)",
			btn: "rgba(25,36,51,0.09)", btnImg: "linear-gradient(145deg, rgba(255,255,255,0.06), rgba(255,255,255,0.01) 62%, rgba(118,186,255,0.025))",
			btnEdge: "#2f3a4c", scrim: "rgba(3,8,16,0.26)",
			red: "239,125,137", green: "112,213,166", amber: "232,189,105",
		}
	}

	return glassSkin{
		float: "rgba(245,248,252,0.17)", floatImg: "linear-gradient(180deg, rgba(255,255,255,0.19), rgba(255,255,255,0.045) 42%, rgba(10,132,255,0.018))",
		edge: "#cdd5df", dock: "rgba(239,244,250,0.72)",
		dockImg:  "linear-gradient(180deg, rgba(255,255,255,0.76), rgba(255,255,255,0.16))",
		dockEdge: "#c3ccd8", field: "rgba(255,255,255,0.62)",
		btn: "rgba(245,248,252,0.08)", btnImg: "linear-gradient(145deg, rgba(255,255,255,0.18), rgba(255,255,255,0.045) 62%, rgba(10,132,255,0.025))",
		btnEdge: "#d5dbe4", scrim: "rgba(28,43,64,0.16)",
		red: "168,52,69", green: "22,115,70", amber: "128,90,19",
	}
}

// glassSurfaceCSS extends the glass look to the surfaces glassCSS does not
// name: small floating widgets, docked panels, the terminal chrome, inset
// fields and buttons. Selectors only restyle fills and edges, so layout and
// the flat themes are untouched.
func glassSurfaceCSS(id string) string {
	k := glassSkinFor(id)

	return fmt.Sprintf(`
.ctx-menu, .popup, .file-drawer, .browse-panel, .file-alert, .hist-tip, .hist-preview { background-color:%[1]s !important; background-image:%[2]s !important; backdrop-filter:blur(30px) saturate(1.3) refract(6px) !important; border-color:%[3]s !important; border-radius:10px !important; }
.palette.search-panel, .toast { background-color:%[4]s !important; }
.tab { background-color:var(--panel-2); }
.toast, .file-nav { background-image:%[2]s !important; backdrop-filter:blur(30px) saturate(1.3) refract(6px) !important; }
.file-nav { background-color:%[1]s !important; }
.details, .activity, .terminal, .workspace-problems { background-color:%[4]s !important; background-image:%[5]s !important; border-color:%[6]s !important; }
.history, .term-head, .term-foot, .term-note { background-color:transparent !important; background-image:none !important; }
.browse-backdrop { background-color:%[7]s !important; }
.filter, .branch-input, .find-input, .explorer-input, .explorer-input-field, .commit-message, .cmdbar, .project-input, .browse-filter, .palette-input { background-color:%[8]s !important; }
.crumb-btn:not(.on):not(.stage):not(.save-btn), .commit-btn, .confirm-btn:not(.primary):not(.danger), .button, .btn:not(.primary):not(.danger):not(.settings-quiet):not(.nav), .hist-btn, .replace-btn:not(.danger), .seg, .term-tab:not(.on), .quick-row, .welcome-card { background-color:%[9]s !important; background-image:%[10]s !important; border-color:%[11]s !important; }
.pbrow:hover, .pbrow:focus-visible, .popup-row.on, .ctx-item:hover, #palette-panel .palette-row.on, #search-panel .palette-row.on { background-color:var(--accent-soft) !important; }
.popup-row:hover { background-color:var(--accent-soft) !important; }
`, k.float, k.floatImg, k.edge, k.dock, k.dockImg, k.dockEdge, k.scrim, k.field, k.btn, k.btnImg, k.btnEdge)
}

// glassTokenCSS retints the semantic wash tokens that component CSS reads
// (merge conflicts, find hits, meta rows) so they follow the glass palette
// instead of the dark-theme literals baked into base.css.
func glassTokenCSS(id string) string {
	k := glassSkinFor(id)
	rgba := func(rgb string, a string) string { return "rgba(" + rgb + "," + a + ")" }

	var b strings.Builder

	b.WriteString("\n:root {")

	for _, a := range []string{"08", "10", "11", "16", "18", "20", "25", "40", "65"} {
		fmt.Fprintf(&b, " --tint-red-%s:%s !important;", a, rgba(k.red, "0."+a))
	}

	fmt.Fprintf(&b, " --tint-green-35:%s !important; --tint-amber-06:%s !important; --tint-amber-07:%s !important; --tint-amber-20:%s !important; --find-hit:%s !important; --find-cur:%s !important; --find-cur-text:var(--bg) !important; }",
		rgba(k.green, "0.35"), rgba(k.amber, "0.06"), rgba(k.amber, "0.07"), rgba(k.amber, "0.2"), rgba(k.amber, "0.28"), rgba(k.amber, "0.62"))

	return b.String()
}

// lineFor and lineSoftFor return the divider colors. The glass themes use
// opaque blends: 1px translucent borders paint near-white on the glass
// panels (bright "edge lines"), while an opaque blend reads as a hairline.
func lineFor(id, line string) string {
	switch id {
	case "glass":
		return "#2f3949"
	case "glass-light":
		return "#d3dae3"
	}

	return line
}

func lineSoftFor(id, line string) string {
	switch id {
	case "glass":
		return "#252e3c"
	case "glass-light":
		return "#dee4eb"
	}

	return line
}
