package server

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

const maxPathDecodePasses = 10

var (
	errInvalidPathEncoding = errors.New("invalid path encoding")
	errPathTooLong         = errors.New("path too long")
	errUnsafePathChars     = errors.New("path contains unsafe characters")
	errPathTraversal       = errors.New("path traversal rejected")
	errBlocklistedPath     = errors.New("path is blocklisted")
	errOutsideMediaRoot    = errors.New("path is outside the configured media roots")
	errHardlinkEscape      = errors.New("hard link points outside the configured media roots")
	errFileChanged         = errors.New("file changed while being opened")
	errNotRegularFile      = errors.New("path is not a regular file")
)

// normalizeRequestPath performs bounded multi-pass URL decoding and Unicode
// compatibility normalization before rejecting traversal and unsafe characters
// in URL path components (for example the /api/epub/{path} route).
func normalizeRequestPath(raw string) (string, error) {
	if len(raw) > maxRequestPathLength {
		return "", errPathTooLong
	}
	decoded := raw
	for range maxPathDecodePasses {
		next, err := url.PathUnescape(decoded)
		if err != nil {
			return "", fmt.Errorf("%w: %v", errInvalidPathEncoding, err)
		}
		if next == decoded {
			break
		}
		decoded = next
	}
	normalized := norm.NFKC.String(decoded)
	if strings.Contains(normalized, "\\") || strings.Contains(normalized, "//") {
		return "", errPathTraversal
	}
	for _, r := range normalized {
		if r == 0 || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Cs, r) {
			return "", errUnsafePathChars
		}
	}
	for _, segment := range strings.Split(normalized, "/") {
		if segment == ".." {
			return "", errPathTraversal
		}
	}
	return normalized, nil
}

// validateFilesystemPath rejects control/format characters and parent-directory
// traversal segments in filesystem paths supplied by API clients. It accepts
// both slash and backslash separators for cross-platform database paths.
func validateFilesystemPath(value string) error {
	if len(value) > maxRequestURLLength {
		return errPathTooLong
	}
	for _, r := range value {
		if r == 0 || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Cs, r) {
			return errUnsafePathChars
		}
	}
	normalized := strings.ReplaceAll(value, "\\", "/")
	for _, segment := range strings.Split(normalized, "/") {
		if segment == ".." {
			return errPathTraversal
		}
	}
	return nil
}

func validateRelativeAssetPath(value string) error {
	if err := validateFilesystemPath(value); err != nil {
		return err
	}
	if strings.Contains(value, "\\") || strings.HasPrefix(value, "/") || filepathIsAbs(value) {
		return errPathTraversal
	}
	return nil
}

func filepathIsAbs(value string) bool {
	if strings.HasPrefix(value, "/") {
		return true
	}
	// Windows drive-letter absolute path (C:\ or C:/).
	return len(value) >= 2 && value[1] == ':' && ((value[0] >= 'A' && value[0] <= 'Z') || (value[0] >= 'a' && value[0] <= 'z'))
}

func mediaPathErrorStatus(err error) int {
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errPathTooLong):
		return 400
	case errors.Is(err, errInvalidPathEncoding), errors.Is(err, errUnsafePathChars):
		return 400
	case errors.Is(err, errPathTraversal), errors.Is(err, errBlocklistedPath),
		errors.Is(err, errOutsideMediaRoot), errors.Is(err, errHardlinkEscape),
		errors.Is(err, errNotRegularFile), errors.Is(err, errFileChanged):
		return 403
	case errors.Is(err, os.ErrPermission):
		return 403
	case errors.Is(err, os.ErrNotExist):
		return 404
	default:
		return 404
	}
}
