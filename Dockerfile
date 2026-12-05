FROM golang:1.26-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /yt-night-queue ./cmd/server

FROM alpine:3.21
RUN apk add --no-cache ffmpeg python3 py3-pip tzdata su-exec ca-certificates \
    && pip3 install --no-cache-dir --break-system-packages -U yt-dlp

COPY --from=builder /yt-night-queue /usr/local/bin/yt-night-queue
COPY entrypoint.sh /entrypoint.sh
RUN chmod +x /entrypoint.sh

ENV PORT=8085 \
    DATA_DIR=/data \
    DOWNLOAD_DIR=/downloads \
    TZ=Asia/Colombo \
    NIGHT_START=00:05 \
    NIGHT_END=06:55 \
    PUID=1000 \
    PGID=1000

EXPOSE 8085
VOLUME ["/data", "/downloads"]
ENTRYPOINT ["/entrypoint.sh"]
CMD ["/usr/local/bin/yt-night-queue"]
