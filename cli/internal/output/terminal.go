package output

import (
	"strconv"
	"strings"
	"unicode"
)

// EscapeTerminalControls renders control characters as visible escapes in terminal output.
func EscapeTerminalControls(value string) string {
	if strings.IndexFunc(value, unicode.IsControl) >= 0 {
		return strconv.QuoteToGraphic(value)
	}
	return value
}
