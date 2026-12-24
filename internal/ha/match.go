package ha

import "path"

// Matches reports whether id matches any pattern (exact or glob).
func Matches(patterns []string, id string) bool {
	for _, p := range patterns {
		if p == id {
			return true
		}
		if ok, _ := path.Match(p, id); ok {
			return true
		}
	}
	return false
}
