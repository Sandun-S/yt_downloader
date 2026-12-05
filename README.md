# YT Night Queue

Self-hosted YouTube playlist & video downloader built with Go, `yt-dlp`, and `ffmpeg`, designed for off-peak night-time data windows and Jellyfin libraries.

## Features
- **Hard Night Window (`00:05–06:55 Asia/Colombo`):** Queue playlists during the day; downloads start automatically at `00:05` and **hard-stop at `06:55`** so daytime data is never burned.
- **Customizable Schedule in UI:** Change Start Time, Hard Stop Time, or toggle 24/7 mode directly from the **Schedule** button in the web UI.
- **Resume-Safe Archive:** Uses `yt-dlp --download-archive` so playlists paused at `06:55` resume remaining videos the next night without re-downloading.
- **Jellyfin-Ready Naming:** Saves playlists to `/downloads/<Playlist Name>/<index> - <Title> [id].mp4` and single videos to `/downloads/Singles/<Title> [id].mp4`.
- **Quality & Item Range:** Supports `1080p`, `720p`, `480p`, `360p`, `270p`, `Audio (MP3)`, and `--playlist-items` (e.g. `1-5`).
- **IDM / Direct Download Support:** Download completed `.mp4` files from the server at LAN speed or extract raw stream URLs (`yt-dlp -g`).
- **Built-in Auth:** Optional HTTP Basic Auth via `AUTH_USER` and `AUTH_PASS`.

---

## Quick Start (Docker Run)

> **Note for GHCR:** Make sure `ghcr.io/sandun-s/yt_downloader` is set to **Public** under GitHub → *Packages* → *Package settings*, or run `docker login ghcr.io` on your server first.

```bash
docker run -d \
  --name yt-downloader \
  --restart unless-stopped \
  -p 8085:8085 \
  -e PUID=1000 \
  -e PGID=1000 \
  -e TZ=Asia/Colombo \
  -e NIGHT_START=00:05 \
  -e NIGHT_END=06:55 \
  -e AUTH_USER=sandun \
  -e AUTH_PASS=change-me-strong-password \
  -v /home/sandun/media-stack/config/yt-downloader:/data \
  -v /mnt/desktop/yt:/downloads \
  ghcr.io/sandun-s/yt_downloader:latest
```

Open `http://<server-ip>:8085` in your browser.

---

## Docker Swarm (`media-stack`)

1. Create the host folders on your Swarm manager node:
   ```bash
   mkdir -p /home/sandun/media-stack/config/yt-downloader /mnt/desktop/yt
   ```

2. Add the `yt-downloader` service from [`docker-compose.swarm.yml`](docker-compose.swarm.yml) to your `media-stack` compose file:
   ```yaml
   services:
     yt-downloader:
       image: ghcr.io/sandun-s/yt_downloader:latest
       environment:
         - PUID=1000
         - PGID=1000
         - TZ=Asia/Colombo
         - PORT=8085
         - NIGHT_START=00:05
         - NIGHT_END=06:55
         - AUTH_USER=sandun
         - AUTH_PASS=change-me-strong-password
       volumes:
         - /home/sandun/media-stack/config/yt-downloader:/data
         - /mnt/desktop/yt:/downloads
       ports:
         - target: 8085
           published: 8085
           protocol: tcp
           mode: host
       networks:
         - hub_net
       deploy:
         replicas: 1
         restart_policy:
           condition: any
         placement:
           constraints:
             - node.role == manager
   ```

3. Deploy / update your stack:
   ```bash
   docker stack deploy -c docker-compose.yml media-stack
   ```
   To pull a newer image later:
   ```bash
   docker service update --image ghcr.io/sandun-s/yt_downloader:latest media-stack_yt-downloader
   ```

4. **Jellyfin Library:** If Jellyfin mounts `/mnt/desktop:/data/desktop`, add `/data/desktop/yt` as a library in Jellyfin.

---

## Environment Variables

| Variable | Default | Description |
| :--- | :--- | :--- |
| `PORT` | `8085` | Web UI & API port |
| `DATA_DIR` | `./data` (`/data` in Docker) | SQLite DB & `archive.txt` path |
| `DOWNLOAD_DIR` | `./downloads` (`/downloads` in Docker) | Target folder for playlists & singles |
| `TZ` | `Asia/Colombo` | Timezone for the night window |
| `NIGHT_START` | `00:05` | Default night window start (`HH:MM`) |
| `NIGHT_END` | `06:55` | Default night window hard-stop (`HH:MM`) |
| `AUTH_USER` | *(empty)* | Basic Auth username (leave empty to disable) |
| `AUTH_PASS` | *(empty)* | Basic Auth password |
| `PUID` / `PGID` | `1000` | File ownership inside Docker |

---

## Local Development

```bash
go test ./...
go run ./cmd/server
```
