package output

import "testing"

func TestEscapeTerminalControls(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  string
	}{
		{name: "printable", value: "safe 文件.txt", want: "safe 文件.txt"},
		{name: "newline and tab", value: "first\nlast\tname", want: `"first\nlast\tname"`},
		{name: "ANSI escape", value: "color\x1b[31m", want: `"color\x1b[31m"`},
		{name: "C1 control", value: "color\u009b31m", want: `"color\u009b31m"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := EscapeTerminalControls(tt.value); got != tt.want {
				t.Errorf("EscapeTerminalControls(%q) = %q, want %q", tt.value, got, tt.want)
			}
		})
	}
}
