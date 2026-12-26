package server

import (
	"errors"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

type mediaPathInfo struct {
	requested string
	resolved  string
	info      os.FileInfo
	root      string
}

func pathWithinRoot(root, candidate string) bool {
	rel, err := filepath.Rel(root, candidate)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." &&
		!strings.HasPrefix(rel, ".."+string(os.PathSeparator)) &&
		!filepath.IsAbs(rel)
}

func (c *Server) resolvedMediaRoots() ([]string, error) {
	if len(c.MediaRoots) == 0 {
		return nil, nil
	}
	roots := make([]string, 0, len(c.MediaRoots))
	for _, root := range c.MediaRoots {
		if strings.TrimSpace(root) == "" {
			continue
		}
		resolved, err := filepath.EvalSymlinks(root)
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(resolved)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, errors.New("media root is not a directory: " + root)
		}
		roots = append(roots, resolved)
	}
	return roots, nil
}

func (c *Server) findMediaRoot(resolvedPath string, roots []string) (string, bool) {
	for _, root := range roots {
		if pathWithinRoot(root, resolvedPath) {
			return root, true
		}
	}
	return "", false
}

func linkCount(info os.FileInfo) (uint64, bool) {
	return platformLinkCount(info)
}

func (c *Server) countLinksWithinRoots(target os.FileInfo, roots []string) (uint64, error) {
	var count uint64
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return nil
			}
			if d.IsDir() {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			if os.SameFile(info, target) {
				count++
			}
			return nil
		})
		if err != nil {
			return count, err
		}
	}
	return count, nil
}

func (c *Server) validateMediaPath(requested string, allowDir bool) (mediaPathInfo, error) {
	if err := validateFilesystemPath(requested); err != nil {
		return mediaPathInfo{}, err
	}
	if c.isPathBlocklisted(requested) {
		return mediaPathInfo{}, errBlocklistedPath
	}
	resolved, err := filepath.EvalSymlinks(requested)
	if err != nil {
		return mediaPathInfo{}, err
	}
	if c.isPathBlocklisted(resolved) {
		return mediaPathInfo{}, errBlocklistedPath
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return mediaPathInfo{}, err
	}
	if !allowDir && !info.Mode().IsRegular() {
		return mediaPathInfo{}, errNotRegularFile
	}
	if info.IsDir() && !allowDir {
		return mediaPathInfo{}, errNotRegularFile
	}

	roots, err := c.resolvedMediaRoots()
	if err != nil {
		return mediaPathInfo{}, err
	}
	root := ""
	if len(roots) > 0 {
		var ok bool
		root, ok = c.findMediaRoot(resolved, roots)
		if !ok {
			return mediaPathInfo{}, errOutsideMediaRoot
		}
		if info.Mode().IsRegular() {
			if nlink, ok := linkCount(info); ok && nlink > 1 {
				inside, countErr := c.countLinksWithinRoots(info, roots)
				if countErr != nil {
					return mediaPathInfo{}, countErr
				}
				if inside < nlink {
					return mediaPathInfo{}, errHardlinkEscape
				}
			}
		}
	}
	return mediaPathInfo{requested: requested, resolved: resolved, info: info, root: root}, nil
}

func openFileChecked(
	resolved string,
	preInfo os.FileInfo,
	opener func(string) (*os.File, error),
	allowDir bool,
) (*os.File, os.FileInfo, error) {
	file, err := opener(resolved)
	if err != nil {
		return nil, nil, err
	}
	postInfo, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, nil, err
	}
	if preInfo != nil && !os.SameFile(preInfo, postInfo) {
		_ = file.Close()
		return nil, nil, errFileChanged
	}
	if postInfo.IsDir() {
		if !allowDir {
			_ = file.Close()
			return nil, nil, errNotRegularFile
		}
	} else if !postInfo.Mode().IsRegular() {
		_ = file.Close()
		return nil, nil, errNotRegularFile
	}
	return file, postInfo, nil
}

func (c *Server) openMediaFile(requested string, allowDir bool) (*os.File, mediaPathInfo, error) {
	validated, err := c.validateMediaPath(requested, allowDir)
	if err != nil {
		return nil, mediaPathInfo{}, err
	}
	if validated.root != "" && validated.resolved != validated.root {
		rootHandle, err := os.OpenRoot(validated.root)
		if err != nil {
			return nil, mediaPathInfo{}, err
		}
		defer func() { _ = rootHandle.Close() }()
		rel, err := filepath.Rel(validated.root, validated.resolved)
		if err != nil {
			return nil, mediaPathInfo{}, err
		}
		file, postInfo, err := openFileChecked(rel, validated.info, rootHandle.Open, allowDir)
		if err != nil {
			return nil, mediaPathInfo{}, err
		}
		validated.info = postInfo
		return file, validated, nil
	}
	file, postInfo, err := openFileChecked(validated.resolved, validated.info, os.Open, allowDir)
	if err != nil {
		return nil, mediaPathInfo{}, err
	}
	validated.info = postInfo
	return file, validated, nil
}

func serveOpenedFile(w http.ResponseWriter, r *http.Request, file *os.File, info os.FileInfo) {
	http.ServeContent(w, r, info.Name(), info.ModTime(), file)
}

func serveMediaFile(c *Server, w http.ResponseWriter, r *http.Request, requested string) error {
	file, validated, err := c.openMediaFile(requested, false)
	if err != nil {
		return err
	}
	defer file.Close()
	if w.Header().Get("Content-Type") == "" {
		if contentType := mime.TypeByExtension(strings.ToLower(filepath.Ext(validated.resolved))); contentType != "" {
			w.Header().Set("Content-Type", contentType)
		}
	}
	serveOpenedFile(w, r, file, validated.info)
	return nil
}

func resolveWithinBase(base, candidate string) (string, bool) {
	resolvedBase, err := filepath.EvalSymlinks(base)
	if err != nil {
		return "", false
	}
	resolvedCandidate, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", false
	}
	if !pathWithinRoot(resolvedBase, resolvedCandidate) {
		return "", false
	}
	return resolvedCandidate, true
}
