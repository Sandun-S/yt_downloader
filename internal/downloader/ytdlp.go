package downloader

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/sandun/yt_downloader/internal/store"
)

// ProgressUpdate reports live download progress from yt-dlp.
type ProgressUpdate struct {
	Percent      float64
	Speed        string
	ETA          string
	CurrentItem  string
	PlaylistName string
	Title        string
	OutputPath   string
}

// Runner wraps yt-dlp execution and output parsing.
type Runner struct {
	BinPath     string
	DataDir     string
	DownloadDir string
}

// FormatSelector returns the yt-dlp -f format string for a quality preset.
func FormatSelector(quality string) string {
	switch quality {
	case "1080":
		return "bestvideo[height<=1080]+bestaudio/best[height<=1080]"
	case "480":
		return "bestvideo[height<=480]+bestaudio/best[height<=480]"
	case "360":
		return "bestvideo[height<=360]+bestaudio/best[height<=360]"
	case "270":
		return "bestvideo[height<=270]+bestaudio/best[height<=270]"
	case "audio":
		return "bestaudio/best"
	case "720":
		fallthrough
	default:
		return "bestvideo[height<=720]+bestaudio/best[height<=720]"
	}
}

// BuildArgs constructs the yt-dlp CLI arguments for a job.
func (r *Runner) BuildArgs(job *store.Job) ([]string, error) {
	baseDir := r.DownloadDir
	if cleanSub := sanitizeSubfolder(job.Subfolder); cleanSub != "" {
		baseDir = filepath.Join(baseDir, cleanSub)
	}
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		return nil, fmt.Errorf("create target dir: %w", err)
	}

	archivePath := filepath.Join(r.DataDir, "archive.txt")
	outTmpl := filepath.Join(baseDir, "%(playlist_title|Singles)s", "%(playlist_index&{} - |)s%(title)s [%(id)s].%(ext)s")

	args := []string{
		"--newline",
		"--continue",
		"--no-overwrites",
		"--windows-filenames",
		"--download-archive", archivePath,
		"--progress-template", "download:PROG:%(progress._percent_str)s|%(progress._speed_str)s|%(progress._eta_str)s",
		"--print", "before_dl:META:%(playlist_title|Singles)s|%(title)s",
		"--print", "after_move:FILE:%(filepath)s",
		"-f", FormatSelector(job.Quality),
		"-o", outTmpl,
	}

	if job.Quality == "audio" {
		args = append(args, "-x", "--audio-format", "mp3")
	} else {
		args = append(args, "--merge-output-format", "mp4")
	}

	if items := strings.TrimSpace(job.PlaylistItems); items != "" {
		args = append(args, "--playlist-items", items)
	}

	args = append(args, job.URL)
	return args, nil
}

// Run executes yt-dlp for the given job and streams progress via onProgress.
func (r *Runner) Run(ctx context.Context, job *store.Job, onProgress func(ProgressUpdate)) error {
	args, err := r.BuildArgs(job)
	if err != nil {
		return err
	}

	cmd := exec.CommandContext(ctx, r.BinPath, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start yt-dlp: %w", err)
	}

	errLines := make(chan string, 32)
	go func() {
		sc := bufio.NewScanner(stderr)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line != "" {
				select {
				case errLines <- line:
				default:
				}
			}
		}
		close(errLines)
	}()

	var lastUpdate ProgressUpdate
	sc := bufio.NewScanner(stdout)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case strings.HasPrefix(line, "PROG:"):
			p := strings.TrimPrefix(line, "PROG:")
			parts := strings.SplitN(p, "|", 3)
			if len(parts) == 3 {
				pctStr := strings.TrimSpace(strings.TrimSuffix(parts[0], "%"))
				if pct, err := strconv.ParseFloat(pctStr, 64); err == nil {
					lastUpdate.Percent = pct
				}
				lastUpdate.Speed = strings.TrimSpace(parts[1])
				lastUpdate.ETA = strings.TrimSpace(parts[2])
				onProgress(lastUpdate)
			}
		case strings.HasPrefix(line, "META:"):
			m := strings.TrimPrefix(line, "META:")
			parts := strings.SplitN(m, "|", 2)
			if len(parts) == 2 {
				lastUpdate.PlaylistName = strings.TrimSpace(parts[0])
				lastUpdate.Title = strings.TrimSpace(parts[1])
				onProgress(lastUpdate)
			}
		case strings.HasPrefix(line, "FILE:"):
			absPath := strings.TrimSpace(strings.TrimPrefix(line, "FILE:"))
			if rel, err := filepath.Rel(r.DownloadDir, absPath); err == nil {
				// For playlists, point OutputPath to the playlist folder; for singles, keep relative file path.
				lastUpdate.OutputPath = filepath.ToSlash(rel)
			}
			onProgress(lastUpdate)
		case strings.Contains(line, "Downloading item "):
			// Example: "[download] Downloading item 2 of 10"
			if idx := strings.Index(line, "Downloading item "); idx != -1 {
				lastUpdate.CurrentItem = strings.TrimSpace(strings.TrimPrefix(line[idx:], "Downloading item "))
				onProgress(lastUpdate)
			}
		}
	}

	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if waitErr != nil {
		var tail []string
		for l := range errLines {
			tail = append(tail, l)
		}
		if len(tail) > 0 {
			return fmt.Errorf("%w: %s", waitErr, tail[len(tail)-1])
		}
		return waitErr
	}
	return nil
}

// ExtractDirectLinks resolves raw stream URLs via yt-dlp -g for optional IDM use.
func (r *Runner) ExtractDirectLinks(ctx context.Context, rawURL, quality, playlistItems string) ([]string, error) {
	args := []string{"-g", "-f", FormatSelector(quality)}
	if items := strings.TrimSpace(playlistItems); items != "" {
		args = append(args, "--playlist-items", items)
	}
	args = append(args, rawURL)

	out, err := exec.CommandContext(ctx, r.BinPath, args...).Output()
	if err != nil {
		return nil, err
	}
	var links []string
	for _, line := range strings.Split(string(out), "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			links = append(links, trimmed)
		}
	}
	return links, nil
}

func sanitizeSubfolder(sub string) string {
	sub = strings.TrimSpace(sub)
	if sub == "" {
		return ""
	}
	sub = strings.ReplaceAll(sub, "..", "")
	sub = strings.Trim(sub, "/\\")
	return filepath.Clean(sub)
}
