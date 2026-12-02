package util

import "strings"

func ContainsPattern(search string) string {
	return LiteralContainsPattern(strings.ToLower(search))
}

// LiteralContainsPattern escapes LIKE metacharacters and preserves the search string's case.
func LiteralContainsPattern(search string) string {
	escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(search)
	return "%" + escaped + "%"
}
