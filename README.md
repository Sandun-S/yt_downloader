# YT Night Queue

Self-hosted YouTube playlist & video downloader built with Go, `yt-dlp`, and `ffmpeg`, designed for off-peak night-time data windows and Jellyfin libraries.

## Features
- **Hard Night Window (`00:05–06:55 Asia/Colombo`):** Queue playlists during the day; downloads start automatically at `00:05` and **hard-stop at `06:55`** so daytime data is never burned.
- **Resume-Safe Archive:** Uses `yt-dlp --download-archive` so playlists paused at `06:55` resume remaining videos the next night without re-downloading.
- **Jellyfin-Ready Naming:** Saves playlists to `/downloads/<Playlist Name>/<index> - <Title> [id].mp4` and single videos to `/downloads/Singles/<Title> [id].mp4`.
- **Quality & Item Range:** Supports `1080p`, `720p`, `480p`, `360p`, `270p`, `Audio (MP3)`, and `--playlist-items` (e.g. `1-5`).
- **IDM / Direct Download Support:** Download completed `.mp4` files from the server at LAN speed or extract raw stream URLs (`yt-dlp -g`).
- **Built-in Auth:** Optional HTTP Basic Auth via `AUTH_USER` and `AUTH_PASS`.

## Build & Deploy (Docker Swarm)
```bash
docker build -t yt-night-queue:latest .
```
Add the service block from `docker-compose.swarm.yml` to your `media-stack` compose file and deploy your stack. Jellyfin will see downloaded files at `/data/desktop/yt` (via `/mnt/desktop:/data/desktop`).

## Local Run
```bash
go test ./...
go run ./cmd/server
```
