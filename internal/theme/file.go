package theme

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/tjcoder-labs/cli/internal/appdir"
)

// ThemeFile is the on-disk shape of a theme. Markers are explicit;
// the loader does not derive.
type ThemeFile struct {
	Name   string `json:"name"`
	Dark   bool   `json:"dark"`
	Colors struct {
		Primary     string `json:"primary"`
		Bright      string `json:"bright"`
		Soft        string `json:"soft"`
		Deep        string `json:"deep"`
		Muted       string `json:"muted"`
		Text        string `json:"text"`
		Dim         string `json:"dim"`
		Faint       string `json:"faint"`
		BgRoot      string `json:"bg.root"`
		BgReasoning string `json:"bg.reasoning"`
		BgActivity  string `json:"bg.activity"`
		BgInput     string `json:"bg.input"`
		BgModal     string `json:"bg.modal"`
		BgSelect    string `json:"bg.select"`
	} `json:"colors"`
}

func (f ThemeFile) toTheme() (Theme, error) {
	c := f.Colors
	th := Theme{
		Dark:        f.Dark,
		Primary:     c.Primary,
		Bright:      c.Bright,
		Soft:        c.Soft,
		Deep:        c.Deep,
		Muted:       c.Muted,
		Text:        c.Text,
		Dim:         c.Dim,
		Faint:       c.Faint,
		BgRoot:      c.BgRoot,
		BgReasoning: c.BgReasoning,
		BgActivity:  c.BgActivity,
		BgInput:     c.BgInput,
		BgModal:     c.BgModal,
		BgSelect:    c.BgSelect,
	}
	for _, h := range th.All() {
		if _, _, _, err := parseHex(h); err != nil {
			return Theme{}, fmt.Errorf("theme: invalid marker %q: %w", h, err)
		}
	}
	return th, nil
}

func fromTheme(name string, t Theme) ThemeFile {
	var f ThemeFile
	f.Name = name
	f.Dark = t.Dark
	f.Colors.Primary = t.Primary
	f.Colors.Bright = t.Bright
	f.Colors.Soft = t.Soft
	f.Colors.Deep = t.Deep
	f.Colors.Muted = t.Muted
	f.Colors.Text = t.Text
	f.Colors.Dim = t.Dim
	f.Colors.Faint = t.Faint
	f.Colors.BgRoot = t.BgRoot
	f.Colors.BgReasoning = t.BgReasoning
	f.Colors.BgActivity = t.BgActivity
	f.Colors.BgInput = t.BgInput
	f.Colors.BgModal = t.BgModal
	f.Colors.BgSelect = t.BgSelect
	return f
}

// ThemesDir returns the global themes directory (appdir.Dir()/themes).
func ThemesDir() (string, error) {
	d, err := appdir.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "themes"), nil
}

// LoadOrInitPurple loads themes/purple.json if present and valid.
// Otherwise it writes Purple() to that path and returns it.
// The returned theme is also installed as Current.
// LoadOrInitPurple installs the active theme (persisted name, default purple).
// Writes the theme file if missing. Compatibility wrapper for startup.
func LoadOrInitPurple() (Theme, error) {
	return LoadActive()
}


// ValidHex reports whether s is a #RRGGBB colour.
func ValidHex(s string) bool {
	_, _, _, err := parseHex(s)
	return err == nil && strings.HasPrefix(normalizeHex(s), "#")
}
