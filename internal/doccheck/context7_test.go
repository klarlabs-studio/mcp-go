package doccheck

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// context7Config mirrors the fields of context7.json this repo uses.
// Limits follow https://context7.com/docs/library-owners and the admin-panel
// limits in https://context7.com/docs/howto/claiming-libraries.
type context7Config struct {
	Schema         string   `json:"$schema"`
	ProjectTitle   string   `json:"projectTitle"`
	Description    string   `json:"description"`
	Folders        []string `json:"folders"`
	ExcludeFolders []string `json:"excludeFolders"`
	ExcludeFiles   []string `json:"excludeFiles"`
	Rules          []string `json:"rules"`
	// Ownership claim (https://context7.com/docs/howto/claiming-libraries):
	// the library page and the public key Context7 generated for it.
	URL       string `json:"url"`
	PublicKey string `json:"public_key"`
}

func TestContext7Config(t *testing.T) {
	root := filepath.Join("..", "..")
	data, err := os.ReadFile(filepath.Join(root, "context7.json"))
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	var cfg context7Config
	if err := dec.Decode(&cfg); err != nil {
		t.Fatalf("context7.json: %v", err)
	}

	checks := []struct {
		name string
		ok   bool
	}{
		{"$schema points at context7", cfg.Schema == "https://context7.com/schema/context7.json"},
		{"projectTitle set, <= 100 chars", cfg.ProjectTitle != "" && len(cfg.ProjectTitle) <= 100},
		{"description set, <= 500 chars", cfg.Description != "" && len(cfg.Description) <= 500},
		{"description names the import path", strings.Contains(cfg.Description, "go.klarlabs.de/mote")},
		{"<= 50 folders", len(cfg.Folders) <= 50},
		{"<= 50 excludeFolders", len(cfg.ExcludeFolders) <= 50},
		{"<= 100 excludeFiles", len(cfg.ExcludeFiles) <= 100},
		{"1..50 rules", len(cfg.Rules) > 0 && len(cfg.Rules) <= 50},
		{"claim url is this library's page, if set", cfg.URL == "" || cfg.URL == "https://context7.com/klarlabs-studio/mote"},
		{"claim public_key is a pk_ key, if set", cfg.PublicKey == "" || strings.HasPrefix(cfg.PublicKey, "pk_")},
		{"claim has both url and public_key, or neither", (cfg.URL == "") == (cfg.PublicKey == "")},
	}
	for _, c := range checks {
		if !c.ok {
			t.Errorf("context7.json: %s", c.name)
		}
	}
	for _, r := range cfg.Rules {
		if len(r) > 255 {
			t.Errorf("rule longer than 255 chars (%d): %q", len(r), r)
		}
		// Context7 rejects a rule that looks like code ("string contains
		// dangerous patterns", 2026-12-06 for a rule with braces and quotes),
		// and one rejected rule disables all of them. Keep rules plain prose.
		if strings.ContainsAny(r, "{}`$<>\"\\") || strings.Contains(r, "...") {
			t.Errorf("rule contains code syntax Context7 rejects ({ } ` $ < > \" \\ or ...): %q", r)
		}
	}
	for _, f := range cfg.ExcludeFiles {
		if strings.ContainsRune(f, '/') {
			t.Errorf("excludeFiles takes file names, not paths: %q", f)
		}
	}
	for _, f := range cfg.Folders {
		if st, err := os.Stat(filepath.Join(root, f)); err != nil || !st.IsDir() {
			t.Errorf("folder %q does not exist", f)
		}
	}
	if !strings.Contains(cfg.Rules[0], "go.klarlabs.de/mote") {
		t.Errorf("first rule must state the import path")
	}
}
