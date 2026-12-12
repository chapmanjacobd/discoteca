package main

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/alecthomas/kong"
	_ "github.com/mattn/go-sqlite3"

	"github.com/chapmanjacobd/discoteca/internal/commands"
	"github.com/chapmanjacobd/discoteca/internal/db"
)

func newTestParser(t *testing.T) *kong.Kong {
	t.Helper()
	cli := &CLI{}
	parser, err := kong.New(cli, kong.Name("disco"))
	if err != nil {
		t.Fatalf("Failed to create parser: %v", err)
	}
	return parser
}

func TestReadmeExamplesParse(t *testing.T) {
	dir := t.TempDir()
	videoDB := filepath.Join(dir, "my_videos.db")
	musicDB := filepath.Join(dir, "my_music.db")
	for _, path := range []string{videoDB, musicDB} {
		conn, err := sql.Open("sqlite3", path)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.InitDB(context.Background(), conn); err != nil {
			conn.Close()
			t.Fatalf("failed to initialize %s: %v", path, err)
		}
		conn.Close()
	}

	readme := generatedReadme(t)
	for _, examples := range commands.SubcommandExamples() {
		for _, example := range examples {
			if !strings.Contains(readme, "$ "+example+"\n") {
				t.Errorf("example is missing from generated README: %s", example)
			}
			example = strings.ReplaceAll(example, "my_videos.db", videoDB)
			example = strings.ReplaceAll(example, "my_music.db", musicDB)
			fields := strings.Fields(example)
			if len(fields) < 2 || fields[0] != "disco" {
				t.Fatalf("invalid example: %q", example)
			}

			parser := newTestParser(t)
			resolved := resolveNestedArgs(fields[1:], collectFlatNames(parser))
			if resolved.Group != "" && !resolved.Matched {
				t.Errorf("example uses unknown nested command: %s", example)
				continue
			}
			if _, err := parser.Parse(resolved.Args); err != nil {
				t.Errorf("example does not parse: %s: %v", example, err)
			}
		}
	}
}

func TestGeneratedReadmeMatchesCheckedInREADME(t *testing.T) {
	got := generatedReadme(t)
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("failed to locate test source")
	}
	path := filepath.Join(filepath.Dir(filename), "..", "..", "README.md")
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read generated README: %v", err)
	}
	if got != string(want) {
		t.Errorf("README.md is stale; regenerate it with `make readme`")
	}
}

func generatedReadme(t *testing.T) string {
	t.Helper()
	parser := newTestParser(t)
	ctx, err := parser.Parse([]string{"readme"})
	if err != nil {
		t.Fatalf("parse readme command: %v", err)
	}
	return commands.RenderReadme(ctx)
}
