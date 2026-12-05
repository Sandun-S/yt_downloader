package web

import (
	"crypto/subtle"
	"embed"
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/sandun/yt_downloader/internal/config"
	"github.com/sandun/yt_downloader/internal/downloader"
	"github.com/sandun/yt_downloader/internal/scheduler"
	"github.com/sandun/yt_downloader/internal/store"
)

//go:embed static/index.html
var staticFS embed.FS

// Server serves the Web UI and JSON API.
type Server struct {
	cfg    *config.Config
	store  *store.Store
	sched  *scheduler.Scheduler
	runner *downloader.Runner
	mux    *http.ServeMux
}

// NewServer initializes routes and middleware.
func NewServer(cfg *config.Config, st *store.Store, sched *scheduler.Scheduler, runner *downloader.Runner) *Server {
	s := &Server{
		cfg:    cfg,
		store:  st,
		sched:  sched,
		runner: runner,
		mux:    http.NewServeMux(),
	}
	s.routes()
	return s
}

// Handler returns the HTTP handler wrapped with optional Basic Auth.
func (s *Server) Handler() http.Handler {
	if s.cfg.AuthUser == "" || s.cfg.AuthPass == "" {
		return s.mux
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		uOK := subtle.ConstantTimeCompare([]byte(user), []byte(s.cfg.AuthUser)) == 1
		pOK := subtle.ConstantTimeCompare([]byte(pass), []byte(s.cfg.AuthPass)) == 1
		if !ok || !uOK || !pOK {
			w.Header().Set("WWW-Authenticate", `Basic realm="YT Night Queue"`)
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		s.mux.ServeHTTP(w, r)
	})
}

func (s *Server) routes() {
	sub, _ := fs.Sub(staticFS, "static")
	s.mux.Handle("/", http.FileServer(http.FS(sub)))
	s.mux.HandleFunc("GET /api/state", s.handleState)
	s.mux.HandleFunc("POST /api/jobs", s.handleCreateJob)
	s.mux.HandleFunc("POST /api/jobs/{id}/action", s.handleJobAction)
	s.mux.HandleFunc("DELETE /api/jobs/{id}", s.handleDeleteJob)
	s.mux.HandleFunc("GET /api/jobs/{id}/files", s.handleJobFiles)
	s.mux.HandleFunc("POST /api/settings", s.handleUpdateSettings)
	s.mux.HandleFunc("POST /api/direct-links", s.handleDirectLinks)
	s.mux.HandleFunc("GET /api/download", s.handleDownloadFile)
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	snap, err := s.sched.Snapshot()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	jobs, err := s.store.ListJobs()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"scheduler": snap,
		"jobs":      jobs,
	})
}

func (s *Server) handleCreateJob(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL           string `json:"url"`
		Quality       string `json:"quality"`
		PlaylistItems string `json:"playlist_items"`
		Subfolder     string `json:"subfolder"`
		Mode          string `json:"mode"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	req.URL = strings.TrimSpace(req.URL)
	if req.URL == "" {
		http.Error(w, "url is required", http.StatusBadRequest)
		return
	}
	if req.Mode != "immediate" {
		req.Mode = "scheduled"
	}

	job := &store.Job{
		URL:           req.URL,
		Quality:       req.Quality,
		PlaylistItems: strings.TrimSpace(req.PlaylistItems),
		Subfolder:     strings.TrimSpace(req.Subfolder),
		Mode:          req.Mode,
		Status:        "queued",
	}
	if err := s.store.CreateJob(job); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.sched.Wake()
	writeJSON(w, http.StatusCreated, job)
}

func (s *Server) handleJobAction(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	var req struct {
		Action string `json:"action"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}

	job, err := s.store.GetJob(id)
	if err != nil {
		http.Error(w, "job not found", http.StatusNotFound)
		return
	}

	switch req.Action {
	case "start_now":
		job.Mode = "immediate"
		job.Status = "queued"
		job.ErrorMsg = ""
	case "pause":
		job.Status = "paused"
		if err := s.store.UpdateJob(job); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		s.sched.CancelJob(id)
		writeJSON(w, http.StatusOK, job)
		return
	case "resume", "retry":
		job.Status = "queued"
		job.ErrorMsg = ""
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
		return
	}

	if err := s.store.UpdateJob(job); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.sched.Wake()
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) handleDeleteJob(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	s.sched.CancelJob(id)
	if err := s.store.DeleteJob(id); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var st store.Settings
	if err := json.NewDecoder(r.Body).Decode(&st); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	if st.NightStart == "" || st.NightEnd == "" {
		http.Error(w, "night_start and night_end are required", http.StatusBadRequest)
		return
	}
	if err := s.store.SaveSettings(st); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.sched.Wake()
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleDirectLinks(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL           string `json:"url"`
		Quality       string `json:"quality"`
		PlaylistItems string `json:"playlist_items"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	links, err := s.runner.ExtractDirectLinks(r.Context(), strings.TrimSpace(req.URL), req.Quality, req.PlaylistItems)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"links": links})
}

func (s *Server) handleJobFiles(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	job, err := s.store.GetJob(id)
	if err != nil {
		http.Error(w, "job not found", http.StatusNotFound)
		return
	}
	if job.OutputPath == "" {
		writeJSON(w, http.StatusOK, []string{})
		return
	}

	absBase, err := filepath.Abs(s.cfg.DownloadDir)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	absTarget := filepath.Clean(filepath.Join(absBase, filepath.FromSlash(job.OutputPath)))
	if !strings.HasPrefix(absTarget, absBase+string(filepath.Separator)) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	// If single video inside Singles/, return just that file; if playlist, list all media files in its folder.
	if job.PlaylistName == "" || job.PlaylistName == "Singles" {
		if _, err := os.Stat(absTarget); err == nil {
			writeJSON(w, http.StatusOK, []string{job.OutputPath})
			return
		}
		writeJSON(w, http.StatusOK, []string{})
		return
	}

	dir := filepath.Dir(absTarget)
	entries, err := os.ReadDir(dir)
	if err != nil {
		writeJSON(w, http.StatusOK, []string{})
		return
	}

	var files []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if ext == ".mp4" || ext == ".mp3" || ext == ".m4a" || ext == ".mkv" || ext == ".webm" {
			rel, err := filepath.Rel(absBase, filepath.Join(dir, e.Name()))
			if err == nil {
				files = append(files, filepath.ToSlash(rel))
			}
		}
	}
	writeJSON(w, http.StatusOK, files)
}

func (s *Server) handleDownloadFile(w http.ResponseWriter, r *http.Request) {
	rel := r.URL.Query().Get("path")
	if rel == "" {
		http.Error(w, "missing path", http.StatusBadRequest)
		return
	}
	absBase, err := filepath.Abs(s.cfg.DownloadDir)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	absTarget := filepath.Clean(filepath.Join(absBase, filepath.FromSlash(rel)))
	if !strings.HasPrefix(absTarget, absBase+string(filepath.Separator)) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	w.Header().Set("Content-Disposition", `attachment; filename="`+filepath.Base(absTarget)+`"`)
	http.ServeFile(w, r, absTarget)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
