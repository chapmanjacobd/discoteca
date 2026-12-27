package sandbox_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chapmanjacobd/discoteca/internal/sandbox"
)

func writeFakeWrapper(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	script := "#!/bin/sh\nfor arg in \"$@\"; do printf '%s\\n' \"$arg\"; done\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func runWrapper(t *testing.T, name string, opts sandbox.Options) []string {
	t.Helper()
	cmd := sandbox.CommandContext(context.Background(), opts, name, "arg-one", "arg-two")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s sandbox command failed: %v", name, err)
	}
	lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return nil
	}
	return lines
}

func requireSequence(t *testing.T, args []string, want ...string) {
	t.Helper()
	for i := 0; i+len(want) <= len(args); i++ {
		if slices.Equal(args[i:i+len(want)], want) {
			return
		}
	}
	t.Errorf("arguments do not contain %q\nargs: %q", want, args)
}

func TestBubblewrapSandboxArgs(t *testing.T) {
	binDir := t.TempDir()
	writeFakeWrapper(t, binDir, "bwrap")

	toolDir := t.TempDir()
	toolPath := filepath.Join(toolDir, "mock-tool")
	if err := os.WriteFile(toolPath, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	inputPath := filepath.Join(t.TempDir(), "input.bin")
	if err := os.WriteFile(inputPath, []byte("input"), 0o644); err != nil {
		t.Fatal(err)
	}
	outputDir := t.TempDir()
	missingOutput := filepath.Join(outputDir, "generated.txt")

	t.Setenv("PATH", binDir+string(os.PathListSeparator)+toolDir+string(os.PathListSeparator)+
		"/usr/bin:/bin")
	t.Setenv("DISCO_SANDBOX", "bwrap")

	args := runWrapper(t, "mock-tool", sandbox.Options{
		ReadOnly:  []string{inputPath},
		ReadWrite: []string{missingOutput},
		Devices:   []string{"/dev/dri"},
		Env:       map[string]string{"EXTRA_SETTING": "value"},
	})

	requireSequence(t, args, "--die-with-parent", "--new-session", "--unshare-all", "--clearenv")
	requireSequence(t, args, "--proc", "/proc", "--dev", "/dev")
	requireSequence(t, args, "--perms", "1777", "--tmpfs", "/tmp")
	requireSequence(t, args, "--perms", "1777", "--tmpfs", "/dev/shm")
	requireSequence(t, args, "--ro-bind", inputPath, inputPath)
	requireSequence(t, args, "--bind", outputDir, outputDir)
	requireSequence(t, args, "--ro-bind", toolPath, toolPath)
	requireSequence(t, args, "--setenv", "HOME", "/tmp")
	requireSequence(t, args, "--setenv", "EXTRA_SETTING", "value")
	requireSequence(t, args, "--chdir", "/tmp", toolPath, "arg-one", "arg-two")
}

func TestUnshareSandboxArgs(t *testing.T) {
	binDir := t.TempDir()
	writeFakeWrapper(t, binDir, "unshare")
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+"/usr/bin:/bin")
	t.Setenv("DISCO_SANDBOX", "unshare")

	args := runWrapper(t, "true", sandbox.Options{})
	requireSequence(t, args, "--user", "--map-root-user")
	requireSequence(t, args, "--mount", "--mount-proc")
	requireSequence(t, args, "--net")
	requireSequence(t, args, "--kill-child")
	if len(args) < 2 || !strings.HasSuffix(args[len(args)-3], "/true") {
		t.Errorf("target executable missing from unshare args: %q", args)
	}
	requireSequence(t, args[len(args)-2:], "arg-one", "arg-two")
}

func TestSandboxDisabledRunsCommandDirectly(t *testing.T) {
	binDir := t.TempDir()
	toolPath := filepath.Join(binDir, "mock-tool")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\"\n"
	if err := os.WriteFile(toolPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+"/usr/bin:/bin")
	t.Setenv("DISCO_SANDBOX", "off")

	args := runWrapper(t, "mock-tool", sandbox.Options{})
	if !slices.Equal(args, []string{"arg-one", "arg-two"}) {
		t.Fatalf("direct command args = %q", args)
	}
}
