// Package session also owns a small, *workspace-independent* prefs
// file that stores cross-workspace UI preferences the user has
// expressed at least once. The most important of these is the
// "last used model" per session type: the TUI and the headless
// `coder -p`/`ask` paths each keep their own remembered model so
// that switching between the two (or switching between workspaces)
// does not wipe the user's choice.
//
// Persisted at $XDG_CONFIG_HOME/tjcoder/coder-cli/prefs.json
// (falling back to ~/.config/tjcoder/coder-cli/prefs.json). The
// file is intentionally outside any workspace so it follows the
// user, not the repo.
package session

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// DefaultModel is the model the TUI / headless paths fall back to
// when neither a per-session-type pref nor an explicit agent
// default is available. It is exported so tests and the README can
// reference the same constant the runtime uses.
const DefaultModel = "minimax-m3:cloud"

// prefsDirName is the directory under the user's config root where
// the prefs file lives. Kept as a constant so tests can construct
// the same path without duplicating the join.
const prefsDirName = "tjcoder/coder-cli"

// prefsFileName is the file inside prefsDirName that holds the
// serialized Prefs document.
const prefsFileName = "prefs.json"

// Prefs is the on-disk shape of the user's cross-workspace UI
// preferences. New fields must be added to Prefs (as omitempty when
// zero values should not appear) and to mergePrefs so a missing
// field in an older file does not wipe a newly-added default.
type Prefs struct {
	// LastModel is the single, shared "most recently selected model"
	// used by both the interactive TUI and the headless
	// `coder -p`/`ask` paths. Selecting a model in either mode records
	// it here so the choice persists across program sessions and
	// across workspaces, regardless of which mode set it.
	LastModel string `json:"last_model,omitempty"`
	// LastTUIModel and LastHeadlessModel are retained only for
	// backward-compatible migration: older prefs files wrote these
	// per-mode slots. They are read as a fallback when LastModel is
	// empty and are no longer written.
	LastTUIModel string `json:"last_tui_model,omitempty"`
	// LastHeadlessModel: see LastTUIModel.
	LastHeadlessModel string `json:"last_headless_model,omitempty"`
	// ModelsByProvider remembers the last model per provider name
	// ("ergo", "ollama-cloud", ...). A model name is only meaningful to the
	// provider that served it (an Ollama tag sent to the ergo gateway is a
	// 404), so each provider keeps its own slot. Older files that only have
	// LastModel are migrated lazily by GetModelForProvider.
	ModelsByProvider map[string]string `json:"models_by_provider,omitempty"`
	// Provider is the provider the user explicitly chose (via --provider).
	// When set it always wins over the automatic ergo-first default.
	Provider string `json:"provider,omitempty"`
	// Theme is reserved for future cross-workspace UI prefs.
	// Not used yet; kept here so the on-disk schema does not
	// shift the first time we add a non-model pref.
	Theme string `json:"theme,omitempty"`
	// IntroSeen records whether the first-launch INTRO.md welcome has
	// been shown. Stored cross-workspace so it appears once, not on
	// every new repo.
	IntroSeen bool `json:"intro_seen,omitempty"`
	// LastSeenVersion is the newest CLI version whose release notes the
	// What's New pane has shown (or that was first installed), so the pane
	// opens once after each upgrade.
	LastSeenVersion string `json:"last_seen_version,omitempty"`
	// TranscriptSync controls mirroring session transcripts into the
	// signed-in tjcoder.com account's conversations. nil = default (on
	// when signed in); false opts out. CODER_TRANSCRIPT_SYNC=0 also opts out.
	TranscriptSync *bool `json:"transcript_sync,omitempty"`
}

// mergePrefs overlays overrides onto base, returning the merged
// view. The two-arg form is what save callers use to make sure a
// partial update (e.g. only flipping LastModel) does not erase
// the other field that the caller did not touch.
func mergePrefs(base, overrides Prefs) Prefs {
	out := base
	if overrides.LastModel != "" {
		out.LastModel = overrides.LastModel
	}
	if overrides.LastTUIModel != "" {
		out.LastTUIModel = overrides.LastTUIModel
	}
	if overrides.LastHeadlessModel != "" {
		out.LastHeadlessModel = overrides.LastHeadlessModel
	}
	if overrides.Provider != "" {
		out.Provider = overrides.Provider
	}
	if len(overrides.ModelsByProvider) > 0 {
		merged := map[string]string{}
		for k, v := range base.ModelsByProvider {
			merged[k] = v
		}
		for k, v := range overrides.ModelsByProvider {
			if v != "" {
				merged[k] = v
			}
		}
		out.ModelsByProvider = merged
	}
	if overrides.Theme != "" {
		out.Theme = overrides.Theme
	}
	if overrides.IntroSeen {
		out.IntroSeen = true
	}
	if overrides.TranscriptSync != nil {
		v := *overrides.TranscriptSync
		out.TranscriptSync = &v
	}
	return out
}

// PrefsPath returns the absolute path of the prefs file. It honors
// $XDG_CONFIG_HOME when set and falls back to ~/.config so the
// file lives in the conventional Linux/macOS location. On Windows
// the same fallback still produces a usable path under %USERPROFILE%.
func PrefsPath() (string, error) {
	root := os.Getenv("XDG_CONFIG_HOME")
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("locate config dir: %w", err)
		}
		root = filepath.Join(home, ".config")
	}
	return filepath.Join(root, prefsDirName, prefsFileName), nil
}

// prefsMu serializes concurrent reads/writes of the prefs file
// from the TUI's runner goroutine and the headless ask path. The
// critical sections are tiny (a few file ops) so contention is
// not a concern in practice.
var prefsMu sync.Mutex

// loadPrefsLocked is the internal loader. Callers must hold prefsMu.
// A missing file is not an error: it returns (zero, false, nil) so
// callers can fall back to the agent's default model without
// surfacing a confusing "no such file" message.
func loadPrefsLocked() (Prefs, bool, error) {
	path, err := PrefsPath()
	if err != nil {
		return Prefs{}, false, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Prefs{}, false, nil
		}
		return Prefs{}, false, err
	}
	var p Prefs
	if err := json.Unmarshal(data, &p); err != nil {
		// Treat a corrupt file the same as a missing one: callers
		// fall back to defaults, and the next Save overwrites it.
		return Prefs{}, false, nil
	}
	return p, true, nil
}

// savePrefsLocked is the internal saver. Callers must hold prefsMu.
// It writes atomically (tmp + rename) so a crash mid-write cannot
// leave a half-written file behind.
func savePrefsLocked(p Prefs) error {
	path, err := PrefsPath()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".prefs-*.json.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return err
	}
	return nil
}

// GetLastModel returns the persisted model. The boolean is false when
// no pref has been recorded yet, so callers know to fall through to
// their next preference source (usually the agent's DefaultModel).
//
// The isTUI argument is retained for API compatibility but no longer
// selects between separate slots: TUI and headless now share a single
// remembered model (Prefs.LastModel). When LastModel is empty, the
// legacy per-mode slots are consulted as a migration fallback.
func GetLastModel(isTUI bool) (string, bool) {
	prefsMu.Lock()
	defer prefsMu.Unlock()
	p, _, err := loadPrefsLocked()
	if err != nil {
		return "", false
	}
	if p.LastModel != "" {
		return p.LastModel, true
	}
	// Migration fallback: honor whichever legacy slot is populated so
	// an existing prefs file keeps working before the first write.
	if p.LastTUIModel != "" {
		return p.LastTUIModel, true
	}
	if p.LastHeadlessModel != "" {
		return p.LastHeadlessModel, true
	}
	return "", false
}

// SetLastModel records model as the user's most recent pick, shared
// across both the TUI and headless modes. Empty model is treated as a
// no-op so callers can pass an uninitialized string without wiping the
// stored value. The isTUI argument is retained for API compatibility.
func SetLastModel(isTUI bool, model string) error {
	if model == "" {
		return nil
	}
	prefsMu.Lock()
	defer prefsMu.Unlock()
	p, _, err := loadPrefsLocked()
	if err != nil {
		// Read failed for some reason other than a missing file
		// (e.g. permission denied). Still try to write a fresh
		// prefs document so the caller's intent is preserved.
		p = Prefs{}
	}
	p.LastModel = model
	return savePrefsLocked(p)
}

// LastModelOrDefault returns the persisted model, falling back to
// fallback when no value has been recorded. It is the one-call helper
// both runtimes use; it guarantees the caller always gets a non-empty
// model.
func LastModelOrDefault(isTUI bool, fallback string) string {
	if m, ok := GetLastModel(isTUI); ok {
		return m
	}
	if fallback != "" {
		return fallback
	}
	return DefaultModel
}

// GetProvider returns the user's explicitly saved provider choice. The
// boolean is false when none has been saved (callers then apply the
// automatic ergo-first default).
func GetProvider() (string, bool) {
	prefsMu.Lock()
	defer prefsMu.Unlock()
	p, _, err := loadPrefsLocked()
	if err != nil || p.Provider == "" {
		return "", false
	}
	// Rewrite the pre-rename gateway slug so an upgraded install does not
	// keep feeding "ergo-gateway" into NewProvider.
	if strings.EqualFold(p.Provider, "ergo-gateway") {
		p.Provider = "ergo"
		_ = savePrefsLocked(p)
	}
	return p.Provider, true
}

// SetProvider records an explicit provider choice. Empty is a no-op.
func SetProvider(name string) error {
	if name == "" {
		return nil
	}
	prefsMu.Lock()
	defer prefsMu.Unlock()
	p, _, err := loadPrefsLocked()
	if err != nil {
		p = Prefs{}
	}
	p.Provider = name
	return savePrefsLocked(p)
}

// ergoProvider is the provider key whose models come from the ergo gateway.
const ergoProvider = "ergo"

// canonicalProviderKey folds the public gateway name onto the internal
// prefs slot so a model saved under "tjcoder" (client.ProviderKey) and one
// saved under "ergo" (legacy/agent defaults) are the same entry.
func canonicalProviderKey(provider string) string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "tjcoder", "ergo", "ergo-gateway":
		return ergoProvider
	}
	return provider
}

// GetModelForProvider returns the remembered model for one provider. A value
// stored under that provider wins. Otherwise the legacy single-slot value
// (LastModel / legacy per-mode slots) is returned as a migration fallback —
// the caller must validate it for providers with a closed model set (ergo
// ignores anything not served by the gateway). Never returns a value written
// for another provider's slot.
func GetModelForProvider(provider string) (string, bool) {
	prefsMu.Lock()
	defer prefsMu.Unlock()
	p, _, err := loadPrefsLocked()
	if err != nil {
		return "", false
	}
	if provider != "" {
		if m := p.ModelsByProvider[canonicalProviderKey(provider)]; m != "" {
			return m, true
		}
	}
	for _, legacy := range []string{p.LastModel, p.LastTUIModel, p.LastHeadlessModel} {
		if legacy != "" {
			return legacy, true
		}
	}
	return "", false
}

// SetModelForProvider records model under provider. For non-ergo providers
// the legacy shared LastModel is kept in step (older builds and the other
// Ollama-flavoured providers read it); the ergo slot never overwrites it, so
// an Ollama-side saved model survives using ergo. Empty model is a no-op.
func SetModelForProvider(provider, model string) error {
	if model == "" {
		return nil
	}
	if provider == "" {
		return SetLastModel(true, model)
	}
	provider = canonicalProviderKey(provider)
	prefsMu.Lock()
	defer prefsMu.Unlock()
	p, _, err := loadPrefsLocked()
	if err != nil {
		p = Prefs{}
	}
	if p.ModelsByProvider == nil {
		p.ModelsByProvider = map[string]string{}
	}
	p.ModelsByProvider[provider] = model
	if provider != ergoProvider {
		p.LastModel = model
	}
	return savePrefsLocked(p)
}

// IntroSeen reports whether the first-launch INTRO.md welcome has
// already been shown to the user.
func IntroSeen() bool {
	prefsMu.Lock()
	defer prefsMu.Unlock()
	p, _, err := loadPrefsLocked()
	if err != nil {
		return false
	}
	return p.IntroSeen
}

// MarkIntroSeen persists the first-launch intro flag so it is shown
// at most once across all workspaces.
func MarkIntroSeen() error {
	prefsMu.Lock()
	defer prefsMu.Unlock()
	p, _, err := loadPrefsLocked()
	if err != nil {
		p = Prefs{}
	}
	p.IntroSeen = true
	return savePrefsLocked(p)
}

// ClearModelForProvider forgets the saved model for one provider only.
func ClearModelForProvider(provider string) error {
	provider = canonicalProviderKey(provider)
	prefsMu.Lock()
	defer prefsMu.Unlock()
	p, _, err := loadPrefsLocked()
	if err != nil {
		return err
	}
	if _, ok := p.ModelsByProvider[provider]; !ok {
		return nil
	}
	delete(p.ModelsByProvider, provider)
	return savePrefsLocked(p)
}

// TranscriptSyncEnabled reports the transcript-sync preference (default true).
func TranscriptSyncEnabled() bool {
	prefsMu.Lock()
	defer prefsMu.Unlock()
	p, _, err := loadPrefsLocked()
	if err != nil || p.TranscriptSync == nil {
		return true
	}
	return *p.TranscriptSync
}

// SetTranscriptSync persists the transcript-sync preference.
func SetTranscriptSync(on bool) error {
	prefsMu.Lock()
	defer prefsMu.Unlock()
	p, _, err := loadPrefsLocked()
	if err != nil {
		p = Prefs{}
	}
	p.TranscriptSync = &on
	return savePrefsLocked(p)
}

// GetLastSeenVersion returns the version recorded by SetLastSeenVersion. The
// boolean is false when none has been recorded yet (a first install).
func GetLastSeenVersion() (string, bool) {
	prefsMu.Lock()
	defer prefsMu.Unlock()
	p, _, err := loadPrefsLocked()
	if err != nil || p.LastSeenVersion == "" {
		return "", false
	}
	return p.LastSeenVersion, true
}

// SetLastSeenVersion records the version whose release notes were shown.
// Empty is a no-op.
func SetLastSeenVersion(v string) error {
	if v == "" {
		return nil
	}
	prefsMu.Lock()
	defer prefsMu.Unlock()
	p, _, err := loadPrefsLocked()
	if err != nil {
		p = Prefs{}
	}
	p.LastSeenVersion = v
	return savePrefsLocked(p)
}
