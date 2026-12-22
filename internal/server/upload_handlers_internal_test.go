package server

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chapmanjacobd/discoteca/internal/testutils"
	"github.com/chapmanjacobd/discoteca/internal/uploader"
)

func TestHandleUploadUnavailable(t *testing.T) {
	cmd := &Server{Databases: []string{"/tmp/library.db"}}
	defer cmd.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/upload", bytes.NewReader(nil))
	w := httptest.NewRecorder()
	cmd.Mux().ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503: %s", w.Code, w.Body.String())
	}
}

func TestHandleUploadReadOnly(t *testing.T) {
	manager, err := uploader.NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()

	cmd := &Server{
		Databases:     []string{"/tmp/library.db"},
		ReadOnly:      true,
		uploadManager: manager,
	}
	defer cmd.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/upload", bytes.NewReader(nil))
	w := httptest.NewRecorder()
	cmd.Mux().ServeHTTP(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: %s", w.Code, w.Body.String())
	}
}

func TestHandleUploadStreamsAndImports(t *testing.T) {
	fixture := testutils.Setup(t)
	defer fixture.Cleanup()

	manager, err := uploader.NewManager(filepath.Join(fixture.TempDir, "uploads"))
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()

	body, contentType := multipartBody(t, "book.txt", "uploaded through HTTP")
	cmd := &Server{
		Databases:     []string{fixture.DBPath},
		uploadManager: manager,
	}
	defer cmd.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/upload", bytes.NewReader(body))
	req.Header.Set("Content-Type", contentType)
	w := httptest.NewRecorder()
	cmd.Mux().ServeHTTP(w, req)

	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202: %s", w.Code, w.Body.String())
	}
	var initial uploader.Status
	if err := json.Unmarshal(w.Body.Bytes(), &initial); err != nil {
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
	if _, err := os.Stat(status.Path); err != nil {
		t.Fatal(err)
	}

	db := fixture.GetDB()
	defer db.Close()
	var importedPath string
	if err := db.QueryRow(`SELECT path FROM media WHERE path = ?`, status.Path).Scan(&importedPath); err != nil {
		t.Fatal(err)
	}
	if importedPath != status.Path {
		t.Fatalf("imported path = %q, want %q", importedPath, status.Path)
	}
}

func multipartBody(t *testing.T, filename, content string) ([]byte, string) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return body.Bytes(), writer.FormDataContentType()
}

func waitForFinishedUpload(t *testing.T, manager uploadService) uploader.Status {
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
