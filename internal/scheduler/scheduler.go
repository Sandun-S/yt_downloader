package scheduler

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sandun/yt_downloader/internal/downloader"
	"github.com/sandun/yt_downloader/internal/store"
)

// StatusSnapshot describes the live scheduler state for the UI.
type StatusSnapshot struct {
	Now            string `json:"now"`
	TimeZone       string `json:"timezone"`
	WindowActive   bool   `json:"window_active"`
	NightEnabled   bool   `json:"night_window_enabled"`
	NightStart     string `json:"night_start"`
	NightEnd       string `json:"night_end"`
	GlobalPaused   bool   `json:"global_paused"`
	ActiveJobID    int64  `json:"active_job_id"`
}

// Scheduler manages queued downloads and enforces the night-time download window.
type Scheduler struct {
	store    *store.Store
	runner   *downloader.Runner
	loc      *time.Location
	tzName   string
	wakeCh   chan struct{}

	mu           sync.Mutex
	activeJobID  int64
	activeMode   string
	activeCancel context.CancelFunc
}

// New creates a Scheduler instance.
func New(st *store.Store, r *downloader.Runner, loc *time.Location, tzName string) *Scheduler {
	return &Scheduler{
		store:  st,
		runner: r,
		loc:    loc,
		tzName: tzName,
		wakeCh: make(chan struct{}, 1),
	}
}

// Wake signals the scheduler loop to re-evaluate immediately.
func (s *Scheduler) Wake() {
	select {
	case s.wakeCh <- struct{}{}:
	default:
	}
}

// CancelJob stops the currently running job if its ID matches.
func (s *Scheduler) CancelJob(jobID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.activeJobID == jobID && s.activeCancel != nil {
		s.activeCancel()
	}
}

// Snapshot returns current window and active job state.
func (s *Scheduler) Snapshot() (StatusSnapshot, error) {
	st, err := s.store.GetSettings()
	if err != nil {
		return StatusSnapshot{}, err
	}
	now := time.Now().In(s.loc)
	s.mu.Lock()
	activeID := s.activeJobID
	s.mu.Unlock()

	return StatusSnapshot{
		Now:          now.Format("15:04"),
		TimeZone:     s.tzName,
		WindowActive: IsInWindow(now, st.NightStart, st.NightEnd),
		NightEnabled: st.NightWindowEnabled,
		NightStart:   st.NightStart,
		NightEnd:     st.NightEnd,
		GlobalPaused: st.GlobalPaused,
		ActiveJobID:  activeID,
	}, nil
}

// Start runs the scheduler loop until ctx is canceled.
func (s *Scheduler) Start(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()

	for {
		s.tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-s.wakeCh:
		case <-ticker.C:
		}
	}
}

func (s *Scheduler) tick(parentCtx context.Context) {
	st, err := s.store.GetSettings()
	if err != nil {
		log.Printf("scheduler: read settings: %v", err)
		return
	}

	now := time.Now().In(s.loc)
	inWindow := !st.NightWindowEnabled || IsInWindow(now, st.NightStart, st.NightEnd)

	// Enforce hard cutoff if a scheduled job is currently running outside the window or paused.
	s.mu.Lock()
	if s.activeJobID != 0 {
		if st.GlobalPaused || (s.activeMode == "scheduled" && !inWindow) {
			if s.activeCancel != nil {
				s.activeCancel()
			}
		}
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()

	if st.GlobalPaused {
		return
	}

	job, err := s.store.NextQueuedJob(inWindow)
	if err != nil {
		log.Printf("scheduler: next queued job: %v", err)
		return
	}
	if job == nil {
		return
	}

	jobCtx, cancel := context.WithCancel(parentCtx)
	s.mu.Lock()
	s.activeJobID = job.ID
	s.activeMode = job.Mode
	s.activeCancel = cancel
	s.mu.Unlock()

	go s.runJob(jobCtx, cancel, job)
}

func (s *Scheduler) runJob(ctx context.Context, cancel context.CancelFunc, job *store.Job) {
	defer func() {
		cancel()
		s.mu.Lock()
		s.activeJobID = 0
		s.activeMode = ""
		s.activeCancel = nil
		s.mu.Unlock()
		s.Wake()
	}()

	job.Status = "downloading"
	job.ErrorMsg = ""
	if err := s.store.UpdateJob(job); err != nil {
		log.Printf("scheduler: mark downloading: %v", err)
	}

	// Best-effort playlist probe so UI can show all sub-videos immediately.
	probeCtx, probeCancel := context.WithTimeout(ctx, 20*time.Second)
	if probe, pErr := s.runner.ProbePlaylist(probeCtx, job.URL, job.PlaylistItems); pErr == nil && probe != nil {
		if len(probe.Items) > 0 {
			if probe.Title != "" && job.PlaylistName == "" {
				job.PlaylistName = probe.Title
			}
			_ = s.store.EnsureJobItems(job.ID, probe.Items)
			_ = s.store.UpdateJob(job)
		} else if probe.Title != "" && job.Title == "" {
			job.Title = probe.Title
			_ = s.store.UpdateJob(job)
		}
	}
	probeCancel()

	var lastSave time.Time
	var lastItemSave time.Time
	err := s.runner.Run(ctx, job, func(u downloader.ProgressUpdate) {
		if u.Title != "" {
			job.Title = u.Title
		}
		if u.PlaylistName != "" && u.PlaylistName != "NA" {
			job.PlaylistName = u.PlaylistName
		}
		if u.OutputPath != "" {
			job.OutputPath = u.OutputPath
		}
		if u.CurrentItem != "" {
			job.CurrentItem = u.CurrentItem
		}
		job.Progress = u.Percent
		job.Speed = u.Speed
		job.ETA = u.ETA

		if u.VideoID != "" {
			if u.ItemDone {
				_ = s.store.UpdateJobItem(job.ID, u.VideoID, "completed", 100)
			} else if time.Since(lastItemSave) >= 800*time.Millisecond {
				lastItemSave = time.Now()
				_ = s.store.UpdateJobItem(job.ID, u.VideoID, "downloading", u.Percent)
			}
		}

		if time.Since(lastSave) >= 800*time.Millisecond {
			lastSave = time.Now()
			_ = s.store.UpdateJob(job)
		}
	})

	// Reload job in case user paused or deleted it while running.
	latest, getErr := s.store.GetJob(job.ID)
	if getErr != nil {
		return
	}
	latest.Title = job.Title
	latest.PlaylistName = job.PlaylistName
	latest.OutputPath = job.OutputPath
	latest.CurrentItem = job.CurrentItem
	latest.Speed = ""
	latest.ETA = ""

	if err == nil {
		latest.Status = "completed"
		latest.Progress = 100
		latest.ErrorMsg = ""
		if items, iErr := s.store.GetJobItems(job.ID); iErr == nil {
			for _, it := range items {
				if it.Status != "completed" {
					_ = s.store.UpdateJobItem(job.ID, it.VideoID, "completed", 100)
				}
			}
		}
		_ = s.store.UpdateJob(latest)
		return
	}

	if errors.Is(err, context.Canceled) {
		// If user explicitly paused it, keep paused; otherwise re-queue for next night window.
		if latest.Status != "paused" {
			latest.Status = "queued"
		}
		_ = s.store.UpdateJob(latest)
		return
	}

	latest.Status = "failed"
	latest.ErrorMsg = err.Error()
	_ = s.store.UpdateJob(latest)
}

// IsInWindow returns true if now falls within [startHHMM, endHHMM).
func IsInWindow(now time.Time, startHHMM, endHHMM string) bool {
	startMin, err1 := parseHHMM(startHHMM)
	endMin, err2 := parseHHMM(endHHMM)
	if err1 != nil || err2 != nil {
		return false
	}
	nowMin := now.Hour()*60 + now.Minute()
	if startMin == endMin {
		return true
	}
	if startMin < endMin {
		return nowMin >= startMin && nowMin < endMin
	}
	// Wrap around midnight (e.g., 23:30 to 06:55)
	return nowMin >= startMin || nowMin < endMin
}

func parseHHMM(s string) (int, error) {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) != 2 {
		return 0, fmt.Errorf("invalid time %q", s)
	}
	h, err := strconv.Atoi(parts[0])
	if err != nil || h < 0 || h > 23 {
		return 0, fmt.Errorf("invalid hour in %q", s)
	}
	m, err := strconv.Atoi(parts[1])
	if err != nil || m < 0 || m > 59 {
		return 0, fmt.Errorf("invalid minute in %q", s)
	}
	return h*60 + m, nil
}
