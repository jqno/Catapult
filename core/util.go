package core

import (
	"os"
	"path/filepath"
	"strings"
)

// FileExists reports whether p is an existing regular file (not a directory).
func FileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}

// CacheRoot is $XDG_CACHE_HOME/catapult, falling back to ~/.cache/catapult.
// Sources that carry a cache (emoji, firefox_bookmarks) write under it.
func CacheRoot() string {
	if x := os.Getenv("XDG_CACHE_HOME"); x != "" {
		return filepath.Join(x, "catapult")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return filepath.Join(home, ".cache", "catapult")
}

// ParseIni parses an INI-style file into sections keyed by [section] header.
func ParseIni(data string) map[string]map[string]string {
	sections := map[string]map[string]string{}
	var cur string
	for _, line := range strings.Split(data, "\n") {
		line = strings.TrimSpace(strings.TrimRight(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			cur = line[1 : len(line)-1]
			sections[cur] = map[string]string{}
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq < 0 || cur == "" {
			continue
		}
		sections[cur][strings.TrimSpace(line[:eq])] = strings.TrimSpace(line[eq+1:])
	}
	return sections
}
