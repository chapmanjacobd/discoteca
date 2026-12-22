// Package uploader manages bounded-memory HTTP uploads and their import jobs.
package uploader

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/chapmanjacobd/discoteca/internal/ingest"
)

const (
	StateIdle      = "idle"
	StateRunning   = "running"
	StateCompleted = "completed"
	StateFailed    = "failed"

	// MaxUploadBytes bounds the size of one uploaded file without adding
	// another configuration flag to the server.
	MaxUploadBytes int64 = 50 << 30
)

var (
	ErrBusy            = errors.New("an upload is already running")
	ErrClosed          = errors.New("uploader is closed")
	ErrInvalidFilename = errors.New("invalid upload filename")
	ErrTooLarge        = errors.New("uploaded file is too large")
)

// Config describes the upload destination.
type Config struct {
	UploadDir string
}

// Status is a point-in-time snapshot of an upload and its import job.
type Status struct {
	ID            string  `json:"id"`
	Filename      string  `json:"filename"`
	Path          string  `json:"path"`
	State         string  `json:"state"`
	Progress      float64 `json:"progress"`
	ProgressText  string  `json:"progress_text"`
	BytesReceived int64   `json:"bytes_received"`
	BytesTotal    int64   `json:"bytes_total"`
	Error         string  `json:"error"`
	Imported      int     `json:"imported"`
	StartedAt     int64   `json:"started_at"`
	EndedAt       int64   `json:"ended_at"`
}

func (s Status) clone() Status {
	return s
}

type job struct {
	status Status
	cancel context.CancelFunc
	done   chan struct{}
}

// Manager owns at most one active upload job.
type Manager struct {
	cfg Config

	mu      sync.Mutex
	current *job
	closed  bool
}

// NewManager creates an upload manager and its destination directory.
func NewManager(uploadDir string) (*Manager, error) {
	if strings.TrimSpace(uploadDir) == "" {
		return nil, errors.New("upload directory is empty")
	}
	absDir, err := filepath.Abs(uploadDir)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve upload directory: %w", err)
	}
	if err := os.MkdirAll(absDir, 0o755); err != nil {
		return nil, fmt.Errorf("failed to create upload directory: %w", err)
	}
	return &Manager{cfg: Config{UploadDir: absDir}}, nil
}

// Config returns the resolved upload configuration.
func (m *Manager) Config() Config {
	return m.cfg
}

// Upload writes one file from reader to disk and starts its asynchronous import.
// The request remains backpressured while the file is being copied.
func (m *Manager) Upload(ctx context.Context, dbPath, filename string, reader io.Reader) (*Status, error) {
	filename, err := sanitizeFilename(filename)
	if err != nil {
		return nil, err
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, ErrClosed
	}
	if m.current != nil && m.current.status.State == StateRunning {
		m.mu.Unlock()
		return nil, ErrBusy
	}

	jobCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	j := &job{
		status: Status{
			ID:           newID(),
			Filename:     filename,
			State:        StateRunning,
			Progress:     0,
			ProgressText: "uploading",
			StartedAt:    time.Now().Unix(),
		},
		cancel: cancel,
		done:   make(chan struct{}),
	}
	m.current = j
	m.mu.Unlock()

	tempFile, err := os.CreateTemp(m.cfg.UploadDir, ".upload-*")
	if err != nil {
		m.fail(j, err.Error())
		return nil, fmt.Errorf("failed to create upload temporary file: %w", err)
	}
	tempPath := tempFile.Name()
	defer func() {
		_ = tempFile.Close()
		if tempPath != "" {
			_ = os.Remove(tempPath)
		}
	}()

	size, err := copyFile(ctx, tempFile, reader, MaxUploadBytes, func(received int64) {
		m.mu.Lock()
		j.status.BytesReceived = received
		j.status.Progress = float64(received) / float64(MaxUploadBytes)
		j.status.ProgressText = "uploading"
		m.mu.Unlock()
	})
	if err != nil {
		if errors.Is(err, context.Canceled) {
			err = errors.New("upload canceled")
		}
		m.fail(j, err.Error())
		return nil, err
	}
	if size == 0 {
		emptyErr := errors.New("uploaded file is empty")
		m.fail(j, emptyErr.Error())
		return nil, emptyErr
	}
	if closeErr := tempFile.Close(); closeErr != nil {
		m.fail(j, closeErr.Error())
		return nil, fmt.Errorf("failed to close upload temporary file: %w", closeErr)
	}

	destination, err := uniqueDestination(m.cfg.UploadDir, filename)
	if err != nil {
		m.fail(j, err.Error())
		return nil, err
	}
	if err := os.Rename(tempPath, destination); err != nil {
		m.fail(j, err.Error())
		return nil, fmt.Errorf("failed to finalize upload: %w", err)
	}
	tempPath = ""

	m.mu.Lock()
	j.status.Path = destination
	j.status.BytesReceived = size
	j.status.BytesTotal = size
	j.status.Progress = 1
	j.status.ProgressText = "importing"
	initial := j.status.clone()
	m.mu.Unlock()

	go m.importFile(jobCtx, j, dbPath, destination)
	return &initial, nil
}

// Status returns the current or most recent upload, or nil if none exists.
func (m *Manager) Status() *Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.current == nil {
		return nil
	}
	status := m.current.status.clone()
	return &status
}

// Close cancels an active import and releases the manager.
func (m *Manager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	j := m.current
	if j != nil {
		j.cancel()
	}
	m.mu.Unlock()

	if j != nil {
		select {
		case <-j.done:
		case <-time.After(5 * time.Second):
		}
	}
}

func (m *Manager) importFile(ctx context.Context, j *job, dbPath, path string) {
	defer close(j.done)
	defer j.cancel()

	imported, err := ingest.ImportFiles(ctx, dbPath, []string{path})
	if err != nil {
		m.finish(j, StateFailed, err.Error(), path, imported)
		return
	}
	m.finish(j, StateCompleted, "", path, imported)
}

func (m *Manager) finish(j *job, state, errorMessage, path string, imported int) {
	m.mu.Lock()
	j.status.State = state
	j.status.Error = errorMessage
	j.status.Path = path
	j.status.Imported = imported
	j.status.EndedAt = time.Now().Unix()
	if state == StateCompleted {
		j.status.Progress = 1
		j.status.ProgressText = "completed"
	}
	m.mu.Unlock()
}

func (m *Manager) fail(j *job, errorMessage string) {
	m.finish(j, StateFailed, errorMessage, "", 0)
	j.cancel()
	close(j.done)
}

func copyFile(
	ctx context.Context,
	dst io.Writer,
	src io.Reader,
	maxBytes int64,
	onProgress func(int64),
) (int64, error) {
	buf := make([]byte, 256*1024)
	var total int64
	for {
		select {
		case <-ctx.Done():
			return total, ctx.Err()
		default:
		}

		n, readErr := src.Read(buf)
		if n > 0 {
			if int64(n) > maxBytes-total {
				return total, ErrTooLarge
			}
			written, writeErr := dst.Write(buf[:n])
			total += int64(written)
			if writeErr != nil {
				return total, writeErr
			}
			if written != n {
				return total, io.ErrShortWrite
			}
			onProgress(total)
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return total, nil
			}
			return total, readErr
		}
	}
}

func sanitizeFilename(filename string) (string, error) {
	filename = strings.TrimSpace(filename)
	if filename == "" || filename == "." || filename == ".." || strings.ContainsAny(filename, `/\`) {
		return "", ErrInvalidFilename
	}
	for _, r := range filename {
		if r == 0 || unicode.IsControl(r) {
			return "", ErrInvalidFilename
		}
	}
	return filename, nil
}

func uniqueDestination(dir, filename string) (string, error) {
	ext := filepath.Ext(filename)
	stem := strings.TrimSuffix(filename, ext)
	for i := range 10000 {
		candidate := filename
		if i > 0 {
			candidate = fmt.Sprintf("%s (%d)%s", stem, i, ext)
		}
		path := filepath.Join(dir, candidate)
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			return path, nil
		} else if err != nil {
			return "", fmt.Errorf("failed to check upload destination: %w", err)
		}
	}
	return "", errors.New("could not find an unused upload filename")
}

func newID() string {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 10)
	}
	return hex.EncodeToString(raw[:])
}
