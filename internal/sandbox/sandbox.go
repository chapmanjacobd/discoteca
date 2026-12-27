// Package sandbox runs untrusted external media tools with narrow filesystem
// access and no network.
//
// On Linux it prefers bubblewrap (bwrap), which builds a fresh filesystem view
// containing only the requested input, output, system runtime directories, and
// a private /tmp. The child gets private network, PID, IPC, UTS, and mount
// namespaces, no inherited environment, and dies with its parent. When bwrap is
// unavailable, unshare is used as a weaker fallback that still isolates network
// and process namespaces but shares the host filesystem. If neither tool works,
// commands run directly so missing tools can report their normal errors.
package sandbox

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/chapmanjacobd/discoteca/internal/logging"
)

const (
	probeTimeout = 2 * time.Second
	standardPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
)

var (
	// visibleSystemDirs are mounted read-only at their host paths so dynamic
	// loaders, shared libraries, fonts, and tool configuration stay available.
	visibleSystemDirs = []string{
		"/usr", "/bin", "/sbin", "/lib", "/lib32", "/lib64", "/libx32",
		"/etc", "/opt", "/nix",
	}

	// protectedParents are directories that must never be bound writable just
	// because an output path beneath them does not exist yet.
	protectedParents = map[string]bool{
		"/": true, "/usr": true, "/bin": true, "/sbin": true, "/lib": true,
		"/lib32": true, "/lib64": true, "/libx32": true, "/etc": true,
		"/opt": true, "/nix": true, "/home": true, "/root": true,
		"/tmp": true, "/var": true, "/var/tmp": true, "/run": true,
		"/dev": true, "/proc": true, "/sys": true,
	}

	detectedSandbox = sync.OnceValue(detectSandbox)
)

// Options describes the host paths an external tool is allowed to access.
// Paths are bound at the same absolute path inside the sandbox.
type Options struct {
	// ReadOnly paths are visible read-only. Directories are bound recursively
	// by the underlying tool.
	ReadOnly []string
	// ReadWrite paths are visible read-write. If a path does not exist yet,
	// the nearest existing non-system parent directory is bound instead.
	ReadWrite []string
	// Devices are device paths or directories exposed from /dev.
	Devices []string
	// Env contains extra environment variables for the child. The rest of the
	// environment is cleared.
	Env map[string]string
}

type sandboxMode int

const (
	modeDirect sandboxMode = iota
	modeBubblewrap
	modeUnshare
)

type bindSpec struct {
	path     string
	writable bool
	device   bool
}

// CommandContext returns an [*exec.Cmd] for name and args wrapped in the best
// available sandbox. Callers can still set Stdout, Stderr, and Stdin on the
// returned command before starting it.
func CommandContext(ctx context.Context, opts Options, name string, args ...string) *exec.Cmd {
	exe := resolveExecutable(name)
	if exe == "" {
		// Preserve the normal "executable not found" error from os/exec.
		return exec.CommandContext(ctx, name, args...)
	}

	switch currentMode() {
	case modeBubblewrap:
		return bubblewrapCommand(ctx, opts, exe, args)
	case modeUnshare:
		return unshareCommand(ctx, opts, exe, args)
	case modeDirect:
		return exec.CommandContext(ctx, name, args...)
	}
	return exec.CommandContext(ctx, name, args...)
}

func resolveExecutable(name string) string {
	path, err := exec.LookPath(name)
	if err != nil {
		return ""
	}
	if abs, absErr := filepath.Abs(path); absErr == nil {
		return abs
	}
	return path
}

func currentMode() sandboxMode {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("DISCO_SANDBOX"))) {
	case "off", "none", "0", "false", "disabled":
		return modeDirect
	case "bwrap", "bubblewrap":
		if _, ok := sandboxBinary("bwrap"); ok {
			return modeBubblewrap
		}
		return modeDirect
	case "unshare":
		if _, ok := sandboxBinary("unshare"); ok {
			return modeUnshare
		}
		return modeDirect
	default:
		return detectedSandbox()
	}
}

func detectSandbox() sandboxMode {
	if bwrap, ok := sandboxBinary("bwrap"); ok && probeBubblewrap(bwrap) {
		return modeBubblewrap
	}
	if unshare, ok := sandboxBinary("unshare"); ok && probeUnshare(unshare) {
		logging.Log.Debug("External tools use unshare fallback sandbox because bubblewrap is unavailable")
		return modeUnshare
	}
	logging.Log.Warn(
		"External tool sandbox unavailable; install bubblewrap for filesystem and network isolation",
	)
	return modeDirect
}

func sandboxBinary(name string) (string, bool) {
	path, err := exec.LookPath(name)
	if err != nil {
		return "", false
	}
	if abs, absErr := filepath.Abs(path); absErr == nil {
		return abs, true
	}
	return path, true
}

func probeBubblewrap(bwrap string) bool {
	truePath := resolveExecutable("true")
	if truePath == "" {
		truePath = "/bin/true"
	}
	return runProbe(bwrap, "--unshare-all", "--die-with-parent", "--ro-bind", "/", "/", truePath)
}

func probeUnshare(unshare string) bool {
	truePath := resolveExecutable("true")
	if truePath == "" {
		truePath = "/bin/true"
	}
	args := append([]string{}, unshareNamespaceArgs()...)
	args = append(args, truePath)
	return runProbe(unshare, args...)
}

func runProbe(name string, args ...string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	return cmd.Run() == nil
}

func bubblewrapCommand(ctx context.Context, opts Options, exe string, args []string) *exec.Cmd {
	bwrap, ok := sandboxBinary("bwrap")
	if !ok {
		return exec.CommandContext(ctx, exe, args...)
	}
	bwrapArgs := buildBubblewrapArgs(opts, exe, args)
	return exec.CommandContext(ctx, bwrap, bwrapArgs...)
}

func buildBubblewrapArgs(opts Options, exe string, args []string) []string {
	out := []string{
		"--die-with-parent",
		"--new-session",
		"--unshare-all",
		"--clearenv",
	}

	for _, dir := range visibleSystemDirs {
		if _, err := os.Stat(dir); err == nil {
			out = append(out, "--ro-bind", dir, dir)
		}
	}

	out = append(out, "--proc", "/proc", "--dev", "/dev")
	out = append(out, "--perms", "1777", "--tmpfs", "/tmp")
	out = append(out, "--perms", "1777", "--tmpfs", "/dev/shm")

	binds := collectBinds(opts, exe)
	for _, bind := range binds {
		if bind.device {
			out = append(out, "--dev-bind", bind.path, bind.path)
		} else if bind.writable {
			out = append(out, "--bind", bind.path, bind.path)
		} else {
			out = append(out, "--ro-bind", bind.path, bind.path)
		}
	}

	env := cleanEnvironment(opts.Env)
	for _, key := range sortedKeys(env) {
		out = append(out, "--setenv", key, env[key])
	}

	out = append(out, "--chdir", "/tmp", exe)
	out = append(out, args...)
	return out
}

func unshareCommand(ctx context.Context, opts Options, exe string, args []string) *exec.Cmd {
	unshare, ok := sandboxBinary("unshare")
	if !ok {
		return exec.CommandContext(ctx, exe, args...)
	}
	unshareArgs := append([]string{}, unshareNamespaceArgs()...)
	unshareArgs = append(unshareArgs, exe)
	unshareArgs = append(unshareArgs, args...)

	cmd := exec.CommandContext(ctx, unshare, unshareArgs...)
	cmd.Dir = os.TempDir()
	cmd.Env = environmentSlice(cleanEnvironment(opts.Env))
	return cmd
}

func unshareNamespaceArgs() []string {
	return []string{
		"--user", "--map-root-user",
		"--mount", "--mount-proc",
		"--pid", "--fork",
		"--net", "--ipc", "--uts",
		"--kill-child",
		"--propagation", "private",
		"--",
	}
}

func collectBinds(opts Options, exe string) []bindSpec {
	var binds []bindSpec

	for _, path := range opts.Devices {
		for _, device := range expandDevice(path) {
			if _, err := os.Lstat(device); err == nil {
				addBind(&binds, device, false, true)
			}
		}
	}
	for _, path := range deviceEnvPaths() {
		for _, device := range expandDevice(path) {
			if _, err := os.Lstat(device); err == nil {
				addBind(&binds, device, false, true)
			}
		}
	}

	for _, path := range opts.ReadOnly {
		addExistingBind(&binds, path, false)
	}
	for _, path := range opts.ReadWrite {
		addWritableBind(&binds, path)
	}
	if !isVisibleSystemPath(exe) {
		addExistingBind(&binds, exe, false)
	}

	sort.SliceStable(binds, func(i, j int) bool {
		leftDepth := strings.Count(binds[i].path, string(os.PathSeparator))
		rightDepth := strings.Count(binds[j].path, string(os.PathSeparator))
		if leftDepth != rightDepth {
			return leftDepth < rightDepth
		}
		if binds[i].writable != binds[j].writable {
			return !binds[i].writable
		}
		return binds[i].path < binds[j].path
	})
	return binds
}

func addBind(binds *[]bindSpec, path string, writable, device bool) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return
	}
	abs = filepath.Clean(abs)
	for i := range *binds {
		if (*binds)[i].path != abs {
			continue
		}
		if writable && !(*binds)[i].writable {
			(*binds)[i].writable = true
		}
		if device {
			(*binds)[i].device = true
		}
		return
	}
	*binds = append(*binds, bindSpec{path: abs, writable: writable, device: device})
}

func addExistingBind(binds *[]bindSpec, path string, writable bool) {
	if strings.TrimSpace(path) == "" {
		return
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return
	}
	if _, statErr := os.Lstat(abs); statErr != nil {
		return
	}
	addBind(binds, abs, writable, false)
}

func addWritableBind(binds *[]bindSpec, path string) {
	if strings.TrimSpace(path) == "" {
		return
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return
	}
	abs = filepath.Clean(abs)
	candidate := abs
	for {
		if _, statErr := os.Lstat(candidate); statErr == nil {
			addBind(binds, candidate, true, false)
			return
		}
		parent := filepath.Dir(candidate)
		if parent == candidate || protectedParents[parent] {
			return
		}
		candidate = parent
	}
}

func expandDevice(path string) []string {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil
	}
	if strings.ContainsAny(path, "*?[") {
		matches, err := filepath.Glob(path)
		if err != nil {
			return nil
		}
		return matches
	}
	return []string{path}
}

func deviceEnvPaths() []string {
	raw := os.Getenv("DISCO_SANDBOX_DEVICES")
	if raw == "" {
		return nil
	}
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ':' || r == ','
	})
	return fields
}

func isVisibleSystemPath(path string) bool {
	clean := filepath.Clean(path)
	for _, dir := range visibleSystemDirs {
		if clean == dir || strings.HasPrefix(clean, dir+string(os.PathSeparator)) {
			return true
		}
	}
	return false
}

func cleanEnvironment(extra map[string]string) map[string]string {
	env := map[string]string{
		"PATH":            standardPath,
		"HOME":            "/tmp",
		"TMPDIR":          "/tmp",
		"XDG_CACHE_HOME":  "/tmp/.cache",
		"XDG_CONFIG_HOME": "/tmp/.config",
		"LANG":            "C.UTF-8",
		"LC_ALL":          "C.UTF-8",
	}
	for key, value := range extra {
		if key == "" {
			continue
		}
		env[key] = value
	}
	return env
}

func environmentSlice(env map[string]string) []string {
	out := make([]string, 0, len(env))
	for _, key := range sortedKeys(env) {
		out = append(out, fmt.Sprintf("%s=%s", key, env[key]))
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
