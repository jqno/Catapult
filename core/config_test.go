package core

import (
	"os"
	"path/filepath"
	"testing"
)

// writeConfig points XDG_CONFIG_HOME at a temp dir with the given config body
// and returns the loaded Config.
func writeConfig(t *testing.T, body string) *Config {
	t.Helper()
	home := t.TempDir()
	dir := filepath.Join(home, "catapult")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", home)
	return LoadConfig()
}

func TestConfigPrefix(t *testing.T) {
	c := writeConfig(t,
		"snippets.email = user@example.com\n"+
			"snippets.address = 123 Main St\n"+
			"apps.enabled = false\n")
	got := c.Prefix("snippets.")
	if len(got) != 2 {
		t.Fatalf("got %d entries want 2: %v", len(got), got)
	}
	if got["email"] != "user@example.com" {
		t.Errorf("email=%q", got["email"])
	}
	if got["address"] != "123 Main St" {
		t.Errorf("address=%q", got["address"])
	}
	// Keys outside the prefix are not returned.
	if _, ok := got["enabled"]; ok {
		t.Errorf("Prefix leaked a key from another namespace: %v", got)
	}
}

// TestConfigSnippetsNamespaceAccepted: a snippets.<label> key survives loading
// (the parser does not drop or reject the namespace) and is readable back.
func TestConfigSnippetsNamespaceAccepted(t *testing.T) {
	c := writeConfig(t, "snippets.whatever = value\n")
	if got := c.String("snippets.whatever", ""); got != "value" {
		t.Errorf("snippets.whatever=%q want value", got)
	}
}
