package theme

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/tjcoder-labs/cli/internal/appdir"
)

// Named is a built-in theme.
type Named struct {
	Name  string
	Theme Theme
}

// Builtins returns the shipped themes. Every theme has explicit markers.
// Purple is the baseline. Red and blue are monochromatic (one primary,
// supporting shades of that hue). Ergo is multi-marker.
func Builtins() []Named {
	return []Named{
		{"purple", Purple()},
		{"red", Red()},
		{"blue", Blue()},
		{"ergo", Ergo()},
		{"rainbow", Rainbow()},
	}
}

// Red is the monochromatic red theme. Markers are the resolved values
// from the dark recipes with primary #E5484D.
func Red() Theme {
	return Theme{
		Dark:        true,
		Primary:     "#E5484D",
		Bright:      "#FFA3A6",
		Soft:        "#FDBEC0",
		Deep:        "#ED3B41",
		Muted:       "#7C3134",
		Text:        "#F5E1E1",
		Dim:         "#B18B8C",
		Faint:       "#6E494B",
		BgRoot:      "#000000",
		BgReasoning: "#140707",
		BgActivity:  "#120505",
		BgInput:     "#240E0F",
		BgModal:     "#3A1718",
		BgSelect:    "#4E2021",
	}
}

// Blue is the monochromatic blue theme. Markers are the resolved values
// from the dark recipes with primary #2F80ED.
func Blue() Theme {
	return Theme{
		Dark:        true,
		Primary:     "#2F80ED",
		Bright:      "#A3CAFF",
		Soft:        "#BED9FD",
		Deep:        "#3B87ED",
		Muted:       "#31517C",
		Text:        "#E1E9F5",
		Dim:         "#8B9BB1",
		Faint:       "#49596E",
		BgRoot:      "#000000",
		BgReasoning: "#070D14",
		BgActivity:  "#050B12",
		BgInput:     "#0E1724",
		BgModal:     "#17263A",
		BgSelect:    "#20344E",
	}
}

// Ergo is the multi-marker theme inspired by the ergo vscode extension.
// Accent is the brand purple; supporting roles are not pure shades of
// that hue so the theme is visibly distinct from purple. Tune
// themes/ergo.json to match the extension more closely.
func Ergo() Theme {
	return Theme{
		Dark:        true,
		Primary:     "#A77CF8",
		Bright:      "#C4B5FD",
		Soft:        "#E9D5FF",
		Deep:        "#7C3AED",
		Muted:       "#5B21B6",
		Text:        "#F5F3FF",
		Dim:         "#C4B5FD",
		Faint:       "#8B5CF6",
		BgRoot:      "#0C0A12",
		BgReasoning: "#161222",
		BgActivity:  "#12101C",
		BgInput:     "#1E1A2E",
		BgModal:     "#2A2440",
		BgSelect:    "#3D3458",
	}
}

// Rainbow walks the spectrum across roles so the UI reads as rainbow,
// not a single hue. Accents are red, orange, yellow, green, blue,
// indigo, violet. Backgrounds carry a faint spectral tint.
func Rainbow() Theme {
	return Theme{
		Dark:        true,
		Primary:     "#FF4D6D", // red
		Bright:      "#FFB020", // orange / gold
		Soft:        "#FFE14D", // yellow
		Deep:        "#3DDC97", // green
		Muted:       "#4CC9F0", // cyan-blue
		Text:        "#F8F7FF",
		Dim:         "#C4B5FD", // violet
		Faint:       "#818CF8", // indigo
		BgRoot:      "#0A0A12",
		BgReasoning: "#140E18", // faint red-violet
		BgActivity:  "#0E1410", // faint green
		BgInput:     "#121018", // faint violet
		BgModal:     "#16120A", // faint amber
		BgSelect:    "#0E1218", // faint blue
	}
}

// ByName returns a built-in theme by name (case-insensitive).
func ByName(name string) (Theme, bool) {
	n := strings.ToLower(strings.TrimSpace(name))
	for _, b := range Builtins() {
		if b.Name == n {
			return b.Theme, true
		}
	}
	return Theme{}, false
}

// ActiveName returns the persisted theme name, or "purple".
func ActiveName() string {
	s := appdir.Load()
	if s.Theme == "" {
		return "purple"
	}
	return strings.ToLower(s.Theme)
}

// SetActive persists the theme name and installs it as Current.
// Writes the theme file if missing so markers are editable.
func SetActive(name string) (Theme, error) {
	th, ok := ByName(name)
	if !ok {
		return Theme{}, fmt.Errorf("unknown theme %q", name)
	}
	name = strings.ToLower(name)
	if err := ensureWritten(name, th); err != nil {
		return Theme{}, err
	}
	if _, err := appdir.Update(func(s *appdir.Settings) { s.Theme = name }); err != nil {
		return Theme{}, err
	}
	// Prefer on-disk (user may have edited markers).
	if disk, err := loadFile(name); err == nil {
		th = disk
	}
	SetCurrent(th)
	return th, nil
}

// LoadActive installs the persisted theme (or purple) as Current.
// Writes the theme file on first run.
func LoadActive() (Theme, error) {
	return SetActive(ActiveName())
}

func ensureWritten(name string, t Theme) error {
	dir, err := ThemesDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(dir, name+".json")
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	f := fromTheme(name, t)
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o600)
}

func loadFile(name string) (Theme, error) {
	dir, err := ThemesDir()
	if err != nil {
		return Theme{}, err
	}
	b, err := os.ReadFile(filepath.Join(dir, name+".json"))
	if err != nil {
		return Theme{}, err
	}
	var f ThemeFile
	if err := json.Unmarshal(b, &f); err != nil {
		return Theme{}, err
	}
	return f.toTheme()
}

// List returns built-in names.
func List() []string {
	out := make([]string, 0, len(Builtins()))
	for _, b := range Builtins() {
		out = append(out, b.Name)
	}
	return out
}
