package core

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

// Config is a flat key=value store. Keys are namespaced by source ID
// (e.g. "apps.enabled") so a new source adds keys without a parser change.
// Unknown keys are logged, not fatal.
type Config struct {
	values map[string]string
}

// Cfg is the loaded configuration, shared by the launcher and every source.
var Cfg *Config

var configDefaults = map[string]string{
	"apps.enabled":              "true",
	"chrome_bookmarks.enabled":  "true",
	"chrome_bookmarks.browser":  "chromium",
	"chrome_bookmarks.binary":   "",
	"chrome_bookmarks.profile":  "auto",
	"emoji.enabled":             "true",
	"emoji.locale":              "en",
	"firefox_bookmarks.enabled": "true",
	"firefox_bookmarks.profile": "default",
	"firefox_bookmarks.browser": "firefox",
	"log.level":                 "error",
	"snippets.enabled":          "true",
}

func init() {
	// Sources read Cfg at Stream/Run time; load a default here so they work
	// even when main() has not run (e.g. in tests). main() reloads it.
	Cfg = LoadConfig()
	SetLogLevel()
}

func configPath() string {
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "catapult", "config")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return filepath.Join(home, ".config", "catapult", "config")
}

// LoadConfig reads the config file; a missing file means all defaults.
func LoadConfig() *Config {
	c := &Config{values: make(map[string]string)}
	p := configPath()
	f, err := os.Open(p)
	if err == nil {
		defer f.Close()
		s := bufio.NewScanner(f)
		for s.Scan() {
			line := strings.TrimSpace(s.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			eq := strings.IndexByte(line, '=')
			if eq < 0 {
				LogWarnf("config: ignoring malformed line: %q", line)
				continue
			}
			k := strings.TrimSpace(line[:eq])
			v := strings.TrimSpace(line[eq+1:])
			c.values[k] = v
		}
	} else if !os.IsNotExist(err) {
		LogWarnf("config: %v", err)
	}
	// Report unknown keys against the defaults map. A source may own a whole
	// namespace of free-form keys (snippets.<label>); those are accepted by
	// prefix rather than enumerated in the defaults map.
	for k := range c.values {
		if _, ok := configDefaults[k]; !ok && !knownKeyPrefix(k) {
			LogWarnf("config: unknown key %q ignored", k)
		}
	}
	return c
}

// knownKeyPrefix reports whether k belongs to a namespace a source defines
// dynamically rather than through configDefaults. The config parser itself
// stays generic; a source that owns a prefix just declares it here.
func knownKeyPrefix(k string) bool {
	return strings.HasPrefix(k, "snippets.")
}

func (c *Config) String(key, def string) string {
	if v, ok := c.values[key]; ok {
		return v
	}
	if d, ok := configDefaults[key]; ok {
		return d
	}
	return def
}

func (c *Config) Bool(key string, def bool) bool {
	v, ok := c.values[key]
	if !ok {
		if d, ok := configDefaults[key]; ok {
			v = d
		} else {
			return def
		}
	}
	switch strings.ToLower(v) {
	case "true", "1", "yes", "on":
		return true
	case "false", "0", "no", "off", "":
		return false
	}
	return def
}

func (c *Config) Int(key string, def int) int {
	v := c.String(key, "")
	if v == "" {
		return def
	}
	n := 0
	neg := false
	i := 0
	if strings.HasPrefix(v, "-") {
		neg = true
		i = 1
	}
	for ; i < len(v); i++ {
		ch := v[i]
		if ch < '0' || ch > '9' {
			return def
		}
		n = n*10 + int(ch-'0')
	}
	if neg {
		n = -n
	}
	return n
}

// Prefix returns the value for every key beginning with prefix, keyed by the
// remaining suffix. A source that enumerates a namespace (e.g. snippets.<label>)
// sorts that list itself so it streams deterministically across runs.
func (c *Config) Prefix(prefix string) map[string]string {
	out := make(map[string]string)
	for k, v := range c.values {
		if suf, ok := strings.CutPrefix(k, prefix); ok {
			out[suf] = v
		}
	}
	return out
}
