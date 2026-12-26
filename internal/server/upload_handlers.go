package server

import (
	"context"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"

	"github.com/chapmanjacobd/discoteca/internal/logging"
	"github.com/chapmanjacobd/discoteca/internal/uploader"
)

type uploadService interface {
	Upload(context.Context, string, string, io.Reader) (*uploader.Status, error)
	Status() *uploader.Status
	Config() uploader.Config
	Close()
}

// HandleUpload accepts one multipart file and imports it into the selected
// database. GET returns the current or most recent upload status.
// POST /api/upload?db=/path/to/library.db
// GET  /api/upload
func (c *Server) HandleUpload(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		c.handleUploadStatus(w)
	case http.MethodPost:
		c.handleUploadRequest(w, r)
	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func (c *Server) handleUploadStatus(w http.ResponseWriter) {
	if c.uploadManager == nil {
		sendError(w, http.StatusServiceUnavailable, "Uploads are unavailable; set --upload-dir")
		return
	}
	status := c.uploadManager.Status()
	if status == nil {
		sendJSON(w, http.StatusOK, uploader.Status{
			State:    uploader.StateIdle,
			Progress: -1,
		})
		return
	}
	sendJSON(w, http.StatusOK, status)
}

func (c *Server) handleUploadRequest(w http.ResponseWriter, r *http.Request) {
	if c.ReadOnly {
		sendError(w, http.StatusForbidden, "Read-only mode")
		return
	}
	if c.uploadManager == nil {
		sendError(w, http.StatusServiceUnavailable, "Uploads are unavailable; set --upload-dir")
		return
	}

	dbPath, err := c.uploadDatabase(r)
	if err != nil {
		logging.Log.Warn("Rejected upload for unknown database", "error", err)
		sendError(w, http.StatusBadRequest, invalidDatabaseFilterMessage)
		return
	}

	mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/form-data" || params["boundary"] == "" {
		sendError(w, http.StatusBadRequest, "Content-Type must be multipart/form-data")
		return
	}

	reader := multipart.NewReader(r.Body, params["boundary"])
	part, err := reader.NextPart()
	if err != nil {
		sendError(w, http.StatusBadRequest, "Multipart upload must contain one file")
		return
	}
	if part.FileName() == "" {
		sendError(w, http.StatusBadRequest, "Multipart upload must contain one file")
		return
	}

	status, err := c.uploadManager.Upload(r.Context(), dbPath, part.FileName(), part)
	if err != nil {
		switch {
		case errors.Is(err, uploader.ErrBusy):
			sendError(w, http.StatusConflict, "An upload is already running")
		case errors.Is(err, uploader.ErrInvalidFilename):
			sendError(w, http.StatusBadRequest, "Invalid upload filename")
		case errors.Is(err, uploader.ErrTooLarge):
			sendError(w, http.StatusRequestEntityTooLarge, "Uploaded file is too large")
		default:
			logging.Log.Error("Upload failed", "error", err)
			sendError(w, http.StatusInsufficientStorage, "Upload failed")
		}
		return
	}
	logging.Audit(r.Context(), "upload_start", "filename", status.Filename, "database", dbPath)
	sendJSON(w, http.StatusAccepted, status)
}

func (c *Server) uploadDatabase(r *http.Request) (string, error) {
	dbPath := r.URL.Query().Get("db")
	if dbPath == "" {
		if len(c.Databases) == 0 {
			return "", errors.New("no target database is configured")
		}
		return c.Databases[0], nil
	}
	dbs, err := c.filterDatabases([]string{dbPath})
	if err != nil {
		return "", err
	}
	return dbs[0], nil
}
