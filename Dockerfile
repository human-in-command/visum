FROM --platform=$BUILDPLATFORM golang:1.24-bookworm AS builder

ENV GOTOOLCHAIN=local

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY embed.go ./
# NOTE(#490): update assistant/locales/ to locales/ once embed.go moves the embedded catalogues.
COPY assistant/locales/ ./assistant/locales/
COPY cmd/ ./cmd/
COPY internal/ ./internal/

ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev

RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64} \
    go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/visum ./cmd/visum

FROM debian:bookworm-slim

ENV XDG_CONFIG_HOME=/config \
    XDG_STATE_HOME=/data \
    VISUM_LANG=en \
    ASSISTANT_CONF=/config/assistant/assistant.ini \
    ASSISTANT_DB=/data/assistant/assistant.db \
    ASSISTANT_ECRITURES_LOG=/data/m365/ecritures.log \
    ASSISTANT_PIECES=/data/assistant/pieces

RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates tzdata \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd --gid 1000 visum \
    && useradd --uid 1000 --gid 1000 --create-home --shell /bin/sh visum \
    && mkdir -p /config/assistant /config/m365 /data/assistant /data/m365 /home/visum/.local \
    && ln -s /config /home/visum/.config \
    && ln -s /data /home/visum/.local/state \
    && chown -R visum:visum /config /data /home/visum \
    && chmod 700 /config /config/assistant /config/m365 /data /data/assistant /data/m365

COPY --from=builder --chmod=0755 /out/visum /usr/local/bin/visum
COPY LICENSE NOTICE /usr/share/licenses/visum/

USER visum
WORKDIR /home/visum

VOLUME ["/config", "/data"]

ENTRYPOINT ["visum"]
CMD ["--help"]
