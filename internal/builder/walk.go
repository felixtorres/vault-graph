package builder

import (
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
)

// walkVault returns a sorted list of vault-relative `.md` paths under root,
// excluding anything matched by ignoreGlobs. Forward slashes everywhere for
// cross-platform consistency.
func walkVault(root string, ignoreGlobs []string) ([]string, error) {
	var paths []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		if shouldIgnore(rel, ignoreGlobs) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.IsDir() && strings.HasSuffix(strings.ToLower(rel), ".md") {
			paths = append(paths, rel)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(paths)
	return paths, nil
}

// shouldIgnore returns true when rel matches any glob. Supports bare
// filepath.Match patterns plus a trailing `/**` that matches anything under
// the prefix — sufficient for the default ignore list (.obsidian/**,
// attachments/**, etc).
func shouldIgnore(rel string, globs []string) bool {
	for _, g := range globs {
		if m, err := filepath.Match(g, rel); err == nil && m {
			return true
		}
		if strings.HasSuffix(g, "/**") {
			prefix := strings.TrimSuffix(g, "/**")
			if rel == prefix || strings.HasPrefix(rel, prefix+"/") {
				return true
			}
		}
	}
	return false
}
