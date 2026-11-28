# ---- build ----
FROM golang:1.24-alpine AS build
WORKDIR /src
COPY go.mod ./
# 依存ライブラリが増えたら go.sum も COPY して go mod download する
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath \
      -ldflags="-s -w -X github.com/molk7i/kadai-bot/internal/cli.Version=${VERSION}" \
      -o /out/kadai-bot ./cmd/kadai-bot \
 && mkdir -p /out/data

# ---- run ----
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build --chown=65532:65532 /out/data /data
COPY --from=build /out/kadai-bot /usr/local/bin/kadai-bot
ENV DATA_DIR=/data \
    TZ=Asia/Tokyo
WORKDIR /data
USER nonroot:nonroot
ENTRYPOINT ["/usr/local/bin/kadai-bot"]
