package api

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path/filepath"

	"github.com/matthewgaksch/outpost/internal/auth"
	"github.com/matthewgaksch/outpost/internal/files"
)

func (s *Server) handleListFiles(w http.ResponseWriter, r *http.Request) {
	_, srv, ok := s.loadServerWithPerm(w, r, auth.PermFilesRead)
	if !ok {
		return
	}
	relDir := r.URL.Query().Get("path")
	entries, err := files.List(s.cfg.ServerDataDir(srv.ID), relDir)
	if err != nil {
		writeFileErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":    relDir,
		"entries": entries,
	})
}

func (s *Server) handleReadFile(w http.ResponseWriter, r *http.Request) {
	_, srv, ok := s.loadServerWithPerm(w, r, auth.PermFilesRead)
	if !ok {
		return
	}
	relPath := r.URL.Query().Get("path")
	data, err := files.ReadFile(s.cfg.ServerDataDir(srv.ID), relPath)
	if err != nil {
		writeFileErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"path":    relPath,
		"content": string(data),
	})
}

func (s *Server) handleWriteFile(w http.ResponseWriter, r *http.Request) {
	_, srv, ok := s.loadServerWithPerm(w, r, auth.PermFilesWrite)
	if !ok {
		return
	}
	var req struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if err := files.WriteFile(s.cfg.ServerDataDir(srv.ID), req.Path, []byte(req.Content)); err != nil {
		writeFileErr(w, err)
		return
	}
	s.invalidateDiskCache(srv.ID)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleUploadFiles(w http.ResponseWriter, r *http.Request) {
	_, srv, ok := s.loadServerWithPerm(w, r, auth.PermFilesWrite)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 512<<20)
	err := r.ParseMultipartForm(64 << 20)
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid multipart upload: "+err.Error())
		return
	}
	relDir := r.URL.Query().Get("path")
	if relDir == "" {
		relDir = r.FormValue("path")
	}
	rootDir := s.cfg.ServerDataDir(srv.ID)

	fhs := r.MultipartForm.File["files"]
	if len(fhs) == 0 {
		fhs = r.MultipartForm.File["file"]
	}
	if len(fhs) == 0 {
		writeError(w, http.StatusBadRequest, "no files provided")
		return
	}
	for _, fh := range fhs {
		src, err := fh.Open()
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		err = files.SaveUpload(rootDir, relDir, fh.Filename, src)
		_ = src.Close()
		if err != nil {
			writeFileErr(w, err)
			return
		}
	}
	s.invalidateDiskCache(srv.ID)
	writeJSON(w, http.StatusOK, map[string]int{"uploaded": len(fhs)})
}

func (s *Server) handlePullFile(w http.ResponseWriter, r *http.Request) {
	u, srv, ok := s.loadServerWithPerm(w, r, auth.PermFilesWrite)
	if !ok {
		return
	}
	var req struct {
		URL      string `json:"url"`
		Path     string `json:"path"`
		Filename string `json:"filename"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	destRel, sz, err := files.PullFromURL(r.Context(), s.cfg.ServerDataDir(srv.ID), req.Path, req.URL, req.Filename)
	if err != nil {
		if errors.Is(err, files.ErrBlockedHost) || errors.Is(err, files.ErrPathEscape) {
			writeError(w, http.StatusForbidden, err.Error())
		} else {
			writeError(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	s.invalidateDiskCache(srv.ID)
	s.recordAudit(u, srv.ID, "file.pull", destRel)
	writeJSON(w, http.StatusOK, map[string]any{
		"path":       destRel,
		"size_bytes": sz,
	})
}

func (s *Server) handleDownloadFile(w http.ResponseWriter, r *http.Request) {
	_, srv, ok := s.loadServerWithPerm(w, r, auth.PermFilesRead)
	if !ok {
		return
	}
	relPath := r.URL.Query().Get("path")
	f, info, err := files.OpenRead(s.cfg.ServerDataDir(srv.ID), relPath)
	if err != nil {
		writeFileErr(w, err)
		return
	}
	defer f.Close()

	cd := mime.FormatMediaType("attachment", map[string]string{"filename": filepath.Base(info.Name())})
	if cd != "" {
		w.Header().Set("Content-Disposition", cd)
	}
	w.Header().Set("Content-Length", fmt.Sprintf("%d", info.Size()))
	w.Header().Set("Content-Type", "application/octet-stream")
	_, _ = io.Copy(w, f)
}

func (s *Server) handleMkdir(w http.ResponseWriter, r *http.Request) {
	_, srv, ok := s.loadServerWithPerm(w, r, auth.PermFilesWrite)
	if !ok {
		return
	}
	var req struct {
		Path string `json:"path"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if err := files.Mkdir(s.cfg.ServerDataDir(srv.ID), req.Path); err != nil {
		writeFileErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleRenameFile(w http.ResponseWriter, r *http.Request) {
	_, srv, ok := s.loadServerWithPerm(w, r, auth.PermFilesWrite)
	if !ok {
		return
	}
	var req struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if err := files.Rename(s.cfg.ServerDataDir(srv.ID), req.From, req.To); err != nil {
		writeFileErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleDeleteFile(w http.ResponseWriter, r *http.Request) {
	_, srv, ok := s.loadServerWithPerm(w, r, auth.PermFilesWrite)
	if !ok {
		return
	}
	var req struct {
		Paths []string `json:"paths"`
		Path  string   `json:"path"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	paths := req.Paths
	if req.Path != "" {
		paths = append(paths, req.Path)
	}
	for _, p := range paths {
		if err := files.Delete(s.cfg.ServerDataDir(srv.ID), p); err != nil {
			writeFileErr(w, err)
			return
		}
	}
	s.invalidateDiskCache(srv.ID)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleCompressFiles(w http.ResponseWriter, r *http.Request) {
	_, srv, ok := s.loadServerWithPerm(w, r, auth.PermFilesWrite)
	if !ok {
		return
	}
	var req struct {
		Paths       []string `json:"paths"`
		Destination string   `json:"destination"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if err := files.Compress(s.cfg.ServerDataDir(srv.ID), req.Paths, req.Destination); err != nil {
		writeFileErr(w, err)
		return
	}
	s.invalidateDiskCache(srv.ID)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleExtractArchive(w http.ResponseWriter, r *http.Request) {
	_, srv, ok := s.loadServerWithPerm(w, r, auth.PermFilesWrite)
	if !ok {
		return
	}
	var req struct {
		Path        string `json:"path"`
		Destination string `json:"destination"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if err := files.Extract(s.cfg.ServerDataDir(srv.ID), req.Path, req.Destination); err != nil {
		writeFileErr(w, err)
		return
	}
	s.invalidateDiskCache(srv.ID)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func writeFileErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, files.ErrPathEscape), errors.Is(err, files.ErrDeleteRoot):
		writeError(w, http.StatusForbidden, err.Error())
	case errors.Is(err, files.ErrFileTooBig), errors.Is(err, files.ErrArchiveTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, err.Error())
	default:
		writeError(w, http.StatusBadRequest, err.Error())
	}
}
