package uploader_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chapmanjacobd/discoteca/internal/testutils"
	"github.com/chapmanjacobd/discoteca/internal/uploader"
)

func TestUploadAndImport(t *testing.T) {
	fixture := testutils.Setup(t)
	defer fixture.Cleanup()

	manager, err := uploader.NewManager(filepath.Join(fixture.TempDir, "uploads"))
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()

	initial, err := manager.Upload(
		context.Background(),
		fixture.DBPath,
		"note.txt",
		strings.NewReader("an uploaded note"),
	)
	if err != nil {
		t.Fatal(err)
	}
	if initial.State != uploader.StateRunning {
		t.Fatalf("initial state = %q, want %q", initial.State, uploader.StateRunning)
	}

	status := waitForFinishedUpload(t, manager)
	if status.State != uploader.StateCompleted {
		t.Fatalf("final status = %#v", status)
	}
	if status.Imported != 1 {
		t.Fatalf("imported = %d, want 1", status.Imported)
	}
	if got, err := os.ReadFile(status.Path); err != nil {
		t.Fatal(err)
	} else if string(got) != "an uploaded note" {
		t.Fatalf("uploaded content = %q", got)
	}
}

func TestUploadRejectsUnsafeFilename(t *testing.T) {
	manager, err := uploader.NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()

	_, err = manager.Upload(context.Background(), "library.db", "../escape.txt", strings.NewReader("data"))
	if !errors.Is(err, uploader.ErrInvalidFilename) {
		t.Fatalf("error = %v, want %v", err, uploader.ErrInvalidFilename)
	}
	if status := manager.Status(); status != nil {
		t.Fatalf("status = %#v, want nil", status)
	}
}

func waitForFinishedUpload(t *testing.T, manager *uploader.Manager) uploader.Status {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if status := manager.Status(); status != nil && status.State != uploader.StateRunning {
			return *status
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("upload did not finish")
	return uploader.Status{}
}
