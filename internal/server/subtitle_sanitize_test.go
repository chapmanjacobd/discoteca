package server

import (
	"strings"
	"testing"
)

func TestSanitizeSubtitleContent(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		wantSubstr []string
		reject     []string
	}{
		{
			name: "removes HTML tags and comments",
			input: "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\n" +
				"<font color=\"red\">Hello</font> <!-- hidden note -->\n",
			wantSubstr: []string{"00:00:01.000 --> 00:00:02.000", "Hello"},
			reject:     []string{"<font", "</font>", "<!--", "hidden note"},
		},
		{
			name: "removes WebVTT STYLE and NOTE blocks but keeps cues",
			input: "WEBVTT\n\nSTYLE\n::cue { color: red }\n\n" +
				"NOTE internal note\nsecond line\n\n" +
				"00:00:01.000 --> 00:00:02.000\nVisible cue\n",
			wantSubstr: []string{"WEBVTT", "Visible cue"},
			reject:     []string{"STYLE", "::cue", "NOTE", "internal note", "second line"},
		},
		{
			name:       "removes dangerous URI schemes",
			input:      "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\njavascript:alert(1)\ndata:text/html,x\nvbscript:msgbox\n",
			wantSubstr: []string{"alert(1)", "text/html,x"},
			reject:     []string{"javascript:", "data:", "vbscript:"},
		},
		{
			name:       "decodes percent-encoded dangerous schemes before stripping",
			input:      "00:00:01.000 --> 00:00:02.000\n%6a%61%76%61%73%63%72%69%70%74%3Aalert(1)\n%2564%2561%2574%2561%253Aevil\n",
			reject:     []string{"javascript", "data:", "j%61vascript"},
			wantSubstr: []string{"alert(1)"},
		},
		{
			name:       "removes control and bidi characters",
			input:      "A\x00B\x07C\u202eD\u200fE\nKeep\ttab\nCRLF\r\n",
			wantSubstr: []string{"ABCDE\nKeep\ttab\nCRLF\r\n"},
			reject:     []string{"\x00", "\x07", "\u202e", "\u200f"},
		},
		{
			name:       "preserves normal WebVTT",
			input:      "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nHello, world!\n\n00:00:03.000 --> 00:00:04.000\nSecond line\n",
			wantSubstr: []string{"WEBVTT", "Hello, world!", "Second line"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := sanitizeSubtitleContent(tc.input)
			for _, want := range tc.wantSubstr {
				if !strings.Contains(got, want) {
					t.Errorf("sanitized content missing %q: %q", want, got)
				}
			}
			for _, bad := range tc.reject {
				if strings.Contains(got, bad) {
					t.Errorf("sanitized content still contains %q: %q", bad, got)
				}
			}
		})
	}
}
