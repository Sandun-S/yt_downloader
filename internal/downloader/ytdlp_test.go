package downloader

import (
	"strings"
	"testing"

	"github.com/sandun/yt_downloader/internal/store"
)

func TestFormatSelector(t *testing.T) {
	if got := FormatSelector("720"); got != "bestvideo[height<=720]+bestaudio/best[height<=720]" {
		t.Fatalf("unexpected 720p format: %s", got)
	}
	if got := FormatSelector("audio"); got != "bestaudio/best" {
		t.Fatalf("unexpected audio format: %s", got)
	}
}

func TestBuildArgs(t *testing.T) {
	tmp := t.TempDir()
	r := &Runner{BinPath: "yt-dlp", DataDir: tmp, DownloadDir: tmp}
	job := &store.Job{
		URL:           "https://www.youtube.com/playlist?list=PL123",
		Quality:       "720",
		PlaylistItems: "1-5",
		Subfolder:     "courses",
	}

	args, err := r.BuildArgs(job)
	if err != nil {
		t.Fatalf("BuildArgs error: %v", err)
	}

	joined := strings.Join(args, " ")
	for _, want := range []string{
		"--merge-output-format mp4",
		"--playlist-items 1-5",
		"--download-archive",
		"bestvideo[height<=720]+bestaudio/best[height<=720]",
		"courses",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected %q in args: %s", want, joined)
		}
	}
}
