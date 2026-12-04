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

// Builtins returns the shipped themes. Purple is the typed baseline.
// Red and blue are monochromatic starting points (New from a primary).
// Ergo is an explicit multi-marker theme inspired by the ergo vscode
// extension; markers may be tuned in the on-disk file.
func Builtins() []Named {
	return []Named{
		{"purple", Purple()},
		{"red", MustNew("#E5484D", true)},
		{"blue", MustNew("#2F80ED", true)},
		{"ergo", Ergo()},
	}
}

// Ergo is the explicit multi-marker theme inspired by the ergo vscode
// extension. Values are starting points; edit themes/ergo.json to tune.
func Ergo() Theme {
	return Theme{
		Dark:        true,
		Primary:     "#A78BFA",
		Bright:      "#C4B5FD",
		Soft:        "#DDD6FE",
		Deep:        "#7C3AED",
		Muted:       "#5B21B6",
		Text:        "#EDE9FE",
		Dim:         "#A78BFA",
		Faint:       "#6D28D9",
		BgRoot:      "#0F0A1A",
		BgReasoning: "#1A1228",
		BgActivity:  "#161022",
		BgInput:     "#221A32",
		BgModal:     "#2A2040",
		BgSelect:    "#3B2A58",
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
// Writes purple.json on first run.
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
