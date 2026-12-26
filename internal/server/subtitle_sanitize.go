package server

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

const (
	// maxSubtitleBytes caps subtitle input and converted output regardless of
	// the media playback size.
	maxSubtitleBytes        int64 = 10 << 20 // 10 MiB
	maxSubtitleDecodePasses       = 3
)

var (
	errSubtitleTooLarge = errors.New("subtitle exceeds maximum allowed size")

	subtitleHTMLCommentRE  = regexp.MustCompile(`(?s)<!--.*?-->`)
	subtitleHTMLTagRE      = regexp.MustCompile(`<[^>]*>`)
	subtitleDangerousURIRE = regexp.MustCompile(
		`(?i)(javascript|data|vbscript|file|about|blob|view-source|chrome|ms-its)\s*:`,
	)
)

// sanitizeSubtitleContent removes control/format characters, HTML markup,
// dangerous URI schemes, and WebVTT STYLE/NOTE blocks before serving a
// subtitle to the browser.
func sanitizeSubtitleContent(content string) string {
	withoutControls := strings.Map(func(r rune) rune {
		switch r {
		case '\n', '\r', '\t':
			return r
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, content)
	decoded := decodePercentEncodingBounded(withoutControls, maxSubtitleDecodePasses)
	withoutBlocks := stripWebVTTMetadataBlocks(decoded)
	withoutComments := subtitleHTMLCommentRE.ReplaceAllString(withoutBlocks, "")
	withoutURIs := subtitleDangerousURIRE.ReplaceAllString(withoutComments, "")
	return subtitleHTMLTagRE.ReplaceAllString(withoutURIs, "")
}

func decodePercentEncodingBounded(value string, maxPasses int) string {
	decoded := value
	for range maxPasses {
		next, err := url.PathUnescape(decoded)
		if err != nil || next == decoded {
			break
		}
		decoded = next
	}
	return decoded
}

// stripWebVTTMetadataBlocks removes STYLE and NOTE blocks, which end at the
// next blank line per the WebVTT specification.
func stripWebVTTMetadataBlocks(content string) string {
	lines := strings.SplitAfter(content, "\n")
	var out strings.Builder
	out.Grow(len(content))
	skipping := false
	for _, line := range lines {
		rawLine := strings.TrimRight(line, "\r\n")
		trimmed := strings.TrimSpace(rawLine)
		if skipping {
			if trimmed == "" {
				skipping = false
			}
			continue
		}
		upper := strings.ToUpper(trimmed)
		if startsWebVTTBlock(upper, "STYLE") || startsWebVTTBlock(upper, "NOTE") {
			skipping = true
			continue
		}
		out.WriteString(line)
	}
	return out.String()
}

func startsWebVTTBlock(upperLine, keyword string) bool {
	if !strings.HasPrefix(upperLine, keyword) {
		return false
	}
	if len(upperLine) == len(keyword) {
		return true
	}
	next := rune(upperLine[len(keyword)])
	return unicode.IsSpace(next) || next == '\t'
}

type limitedBuffer struct {
	buf   []byte
	limit int64
	err   error
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.err != nil {
		return 0, b.err
	}
	remaining := b.limit - int64(len(b.buf))
	if int64(len(p)) > remaining {
		if remaining > 0 {
			b.buf = append(b.buf, p[:remaining]...)
		}
		b.err = errSubtitleTooLarge
		return len(p), b.err
	}
	b.buf = append(b.buf, p...)
	return len(p), nil
}
