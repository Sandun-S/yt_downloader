package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

// JobItem represents a single video within a playlist download job.
type JobItem struct {
	ID        int64   `json:"id"`
	JobID     int64   `json:"job_id"`
	ItemIndex int     `json:"item_index"`
	VideoID   string  `json:"video_id"`
	Title     string  `json:"title"`
	Status    string  `json:"status"` // "queued" | "downloading" | "completed" | "skipped"
	Progress  float64 `json:"progress"`
}

// Job represents a single download task (single video or playlist).
type Job struct {
	ID            int64     `json:"id"`
	URL           string    `json:"url"`
	Title         string    `json:"title"`
	PlaylistName  string    `json:"playlist_name"`
	Quality       string    `json:"quality"`
	PlaylistItems string    `json:"playlist_items"`
	Subfolder     string    `json:"subfolder"`
	Mode          string    `json:"mode"`   // "scheduled" | "immediate"
	Status        string    `json:"status"` // "queued" | "downloading" | "completed" | "failed" | "paused"
	Progress      float64   `json:"progress"`
	Speed         string    `json:"speed"`
	ETA           string    `json:"eta"`
	CurrentItem   string    `json:"current_item"`
	OutputPath    string    `json:"output_path"`
	ErrorMsg      string    `json:"error_msg"`
	Items         []JobItem `json:"items,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// Settings holds persisted scheduler and app settings.
type Settings struct {
	NightWindowEnabled bool   `json:"night_window_enabled"`
	NightStart         string `json:"night_start"`
	NightEnd           string `json:"night_end"`
	GlobalPaused       bool   `json:"global_paused"`
}

// Store wraps SQLite persistence for jobs and settings.
type Store struct {
	db *sql.DB
}

// Open initializes the SQLite database in dataDir/yt_downloader.db.
func Open(dataDir, defaultStart, defaultEnd string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	dbPath := filepath.Join(dataDir, "yt_downloader.db")
	db, err := sql.Open("sqlite", dbPath+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)

	s := &Store{db: db}
	if err := s.migrate(defaultStart, defaultEnd); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the underlying database connection.
func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) migrate(defaultStart, defaultEnd string) error {
	schema := `
	CREATE TABLE IF NOT EXISTS jobs (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		url TEXT NOT NULL,
		title TEXT NOT NULL DEFAULT '',
		playlist_name TEXT NOT NULL DEFAULT '',
		quality TEXT NOT NULL DEFAULT '720',
		playlist_items TEXT NOT NULL DEFAULT '',
		subfolder TEXT NOT NULL DEFAULT '',
		mode TEXT NOT NULL DEFAULT 'scheduled',
		status TEXT NOT NULL DEFAULT 'queued',
		progress REAL NOT NULL DEFAULT 0,
		speed TEXT NOT NULL DEFAULT '',
		eta TEXT NOT NULL DEFAULT '',
		current_item TEXT NOT NULL DEFAULT '',
		output_path TEXT NOT NULL DEFAULT '',
		error_msg TEXT NOT NULL DEFAULT '',
		created_at DATETIME NOT NULL,
		updated_at DATETIME NOT NULL
	);
	CREATE TABLE IF NOT EXISTS job_items (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		job_id INTEGER NOT NULL,
		item_index INTEGER NOT NULL,
		video_id TEXT NOT NULL,
		title TEXT NOT NULL,
		status TEXT NOT NULL DEFAULT 'queued',
		progress REAL NOT NULL DEFAULT 0,
		FOREIGN KEY (job_id) REFERENCES jobs(id) ON DELETE CASCADE
	);
	CREATE INDEX IF NOT EXISTS idx_job_items_job_id ON job_items(job_id);
	CREATE TABLE IF NOT EXISTS settings (
		id INTEGER PRIMARY KEY CHECK (id = 1),
		night_window_enabled INTEGER NOT NULL DEFAULT 1,
		night_start TEXT NOT NULL,
		night_end TEXT NOT NULL,
		global_paused INTEGER NOT NULL DEFAULT 0
	);`
	if _, err := s.db.Exec(schema); err != nil {
		return fmt.Errorf("migrate schema: %w", err)
	}

	_, err := s.db.Exec(`
		INSERT OR IGNORE INTO settings (id, night_window_enabled, night_start, night_end, global_paused)
		VALUES (1, 1, ?, ?, 0)
	`, defaultStart, defaultEnd)
	if err != nil {
		return fmt.Errorf("seed settings: %w", err)
	}
	return nil
}

// ResetInterruptedJobs moves any jobs stuck in "downloading" back to "queued".
func (s *Store) ResetInterruptedJobs() error {
	if _, err := s.db.Exec(`
		UPDATE jobs SET status = 'queued', speed = '', eta = '', updated_at = ?
		WHERE status = 'downloading'
	`, time.Now().UTC()); err != nil {
		return err
	}
	_, err := s.db.Exec(`UPDATE job_items SET status = 'queued' WHERE status = 'downloading'`)
	return err
}

// CreateJob inserts a new download job and returns its assigned ID.
func (s *Store) CreateJob(j *Job) error {
	now := time.Now().UTC()
	j.CreatedAt = now
	j.UpdatedAt = now
	if j.Status == "" {
		j.Status = "queued"
	}
	if j.Mode == "" {
		j.Mode = "scheduled"
	}
	if j.Quality == "" {
		j.Quality = "720"
	}

	res, err := s.db.Exec(`
		INSERT INTO jobs (url, title, playlist_name, quality, playlist_items, subfolder, mode, status, progress, speed, eta, current_item, output_path, error_msg, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, j.URL, j.Title, j.PlaylistName, j.Quality, j.PlaylistItems, j.Subfolder, j.Mode, j.Status, j.Progress, j.Speed, j.ETA, j.CurrentItem, j.OutputPath, j.ErrorMsg, j.CreatedAt, j.UpdatedAt)
	if err != nil {
		return err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return err
	}
	j.ID = id
	return nil
}

// ListJobs returns all jobs ordered newest first.
func (s *Store) ListJobs() ([]Job, error) {
	rows, err := s.db.Query(`
		SELECT id, url, title, playlist_name, quality, playlist_items, subfolder, mode, status, progress, speed, eta, current_item, output_path, error_msg, created_at, updated_at
		FROM jobs ORDER BY id DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	jobs := []Job{}
	for rows.Next() {
		var j Job
		if err := rows.Scan(
			&j.ID, &j.URL, &j.Title, &j.PlaylistName, &j.Quality, &j.PlaylistItems,
			&j.Subfolder, &j.Mode, &j.Status, &j.Progress, &j.Speed, &j.ETA,
			&j.CurrentItem, &j.OutputPath, &j.ErrorMsg, &j.CreatedAt, &j.UpdatedAt,
		); err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	itemRows, err := s.db.Query(`
		SELECT id, job_id, item_index, video_id, title, status, progress
		FROM job_items ORDER BY job_id DESC, item_index ASC
	`)
	if err != nil {
		return jobs, nil
	}
	defer itemRows.Close()

	byJob := make(map[int64][]JobItem)
	for itemRows.Next() {
		var it JobItem
		if err := itemRows.Scan(&it.ID, &it.JobID, &it.ItemIndex, &it.VideoID, &it.Title, &it.Status, &it.Progress); err == nil {
			byJob[it.JobID] = append(byJob[it.JobID], it)
		}
	}
	for i := range jobs {
		if items, ok := byJob[jobs[i].ID]; ok {
			jobs[i].Items = items
		}
	}
	return jobs, nil
}

// GetJob returns a single job by ID.
func (s *Store) GetJob(id int64) (*Job, error) {
	var j Job
	err := s.db.QueryRow(`
		SELECT id, url, title, playlist_name, quality, playlist_items, subfolder, mode, status, progress, speed, eta, current_item, output_path, error_msg, created_at, updated_at
		FROM jobs WHERE id = ?
	`, id).Scan(
		&j.ID, &j.URL, &j.Title, &j.PlaylistName, &j.Quality, &j.PlaylistItems,
		&j.Subfolder, &j.Mode, &j.Status, &j.Progress, &j.Speed, &j.ETA,
		&j.CurrentItem, &j.OutputPath, &j.ErrorMsg, &j.CreatedAt, &j.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &j, nil
}

// NextQueuedJob returns the oldest queued job matching allowedModes.
func (s *Store) NextQueuedJob(includeScheduled bool) (*Job, error) {
	query := `
		SELECT id, url, title, playlist_name, quality, playlist_items, subfolder, mode, status, progress, speed, eta, current_item, output_path, error_msg, created_at, updated_at
		FROM jobs WHERE status = 'queued'`
	if !includeScheduled {
		query += ` AND mode = 'immediate'`
	}
	query += ` ORDER BY CASE WHEN mode = 'immediate' THEN 0 ELSE 1 END, id ASC LIMIT 1`

	var j Job
	err := s.db.QueryRow(query).Scan(
		&j.ID, &j.URL, &j.Title, &j.PlaylistName, &j.Quality, &j.PlaylistItems,
		&j.Subfolder, &j.Mode, &j.Status, &j.Progress, &j.Speed, &j.ETA,
		&j.CurrentItem, &j.OutputPath, &j.ErrorMsg, &j.CreatedAt, &j.UpdatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &j, nil
}

// UpdateJob persists mutable fields of a job.
func (s *Store) UpdateJob(j *Job) error {
	j.UpdatedAt = time.Now().UTC()
	_, err := s.db.Exec(`
		UPDATE jobs SET
			title = ?, playlist_name = ?, mode = ?, status = ?, progress = ?,
			speed = ?, eta = ?, current_item = ?, output_path = ?, error_msg = ?, updated_at = ?
		WHERE id = ?
	`, j.Title, j.PlaylistName, j.Mode, j.Status, j.Progress, j.Speed, j.ETA, j.CurrentItem, j.OutputPath, j.ErrorMsg, j.UpdatedAt, j.ID)
	return err
}

// DeleteJob removes a job record and its items by ID.
func (s *Store) DeleteJob(id int64) error {
	_, _ = s.db.Exec(`DELETE FROM job_items WHERE job_id = ?`, id)
	_, err := s.db.Exec(`DELETE FROM jobs WHERE id = ?`, id)
	return err
}

// EnsureJobItems inserts playlist sub-items if none exist yet for jobID.
func (s *Store) EnsureJobItems(jobID int64, items []JobItem) error {
	var count int
	if err := s.db.QueryRow(`SELECT COUNT(1) FROM job_items WHERE job_id = ?`, jobID).Scan(&count); err != nil {
		return err
	}
	if count > 0 || len(items) == 0 {
		return nil
	}

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`
		INSERT INTO job_items (job_id, item_index, video_id, title, status, progress)
		VALUES (?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, it := range items {
		status := it.Status
		if status == "" {
			status = "queued"
		}
		if _, err := stmt.Exec(jobID, it.ItemIndex, it.VideoID, it.Title, status, it.Progress); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// UpdateJobItem updates status and progress for a specific video in a job.
func (s *Store) UpdateJobItem(jobID int64, videoID, status string, progress float64) error {
	_, err := s.db.Exec(`
		UPDATE job_items SET status = ?, progress = ?
		WHERE job_id = ? AND video_id = ?
	`, status, progress, jobID, videoID)
	return err
}

// GetJobItems returns all sub-items for a job ordered by item_index.
func (s *Store) GetJobItems(jobID int64) ([]JobItem, error) {
	rows, err := s.db.Query(`
		SELECT id, job_id, item_index, video_id, title, status, progress
		FROM job_items WHERE job_id = ? ORDER BY item_index ASC
	`, jobID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []JobItem
	for rows.Next() {
		var it JobItem
		if err := rows.Scan(&it.ID, &it.JobID, &it.ItemIndex, &it.VideoID, &it.Title, &it.Status, &it.Progress); err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	return items, rows.Err()
}

// GetSettings returns the persisted scheduler settings.
func (s *Store) GetSettings() (Settings, error) {
	var st Settings
	var enabled, paused int
	err := s.db.QueryRow(`
		SELECT night_window_enabled, night_start, night_end, global_paused
		FROM settings WHERE id = 1
	`).Scan(&enabled, &st.NightStart, &st.NightEnd, &paused)
	if err != nil {
		return st, err
	}
	st.NightWindowEnabled = enabled == 1
	st.GlobalPaused = paused == 1
	return st, nil
}

// SaveSettings updates the persisted scheduler settings.
func (s *Store) SaveSettings(st Settings) error {
	enabled := 0
	if st.NightWindowEnabled {
		enabled = 1
	}
	paused := 0
	if st.GlobalPaused {
		paused = 1
	}
	_, err := s.db.Exec(`
		UPDATE settings SET night_window_enabled = ?, night_start = ?, night_end = ?, global_paused = ?
		WHERE id = 1
	`, enabled, st.NightStart, st.NightEnd, paused)
	return err
}
