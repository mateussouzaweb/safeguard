FROM --platform=$BUILDPLATFORM golang:1.24-alpine AS build

WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY src/ ./src/

ARG TARGETOS
ARG TARGETARCH
ARG SAFEGUARD_VERSION=development
RUN CGO_ENABLED=0 GOOS="${TARGETOS:-linux}" GOARCH="${TARGETARCH:-$(go env GOARCH)}" \
    go build -buildvcs=false -trimpath -ldflags "-X main.version=$SAFEGUARD_VERSION" -o /out/safeguard ./cmd/safeguard

FROM alpine:3.22

RUN apk add --no-cache ca-certificates docker-cli docker-cli-compose restic borgbackup rclone rsync
COPY --from=build /out/safeguard /usr/local/bin/safeguard

RUN ln -s safeguard /usr/local/bin/backup \
    && ln -s safeguard /usr/local/bin/sync \
    && ln -s safeguard /usr/local/bin/download \
    && ln -s safeguard /usr/local/bin/list \
    && ln -s safeguard /usr/local/bin/inspect \
    && ln -s safeguard /usr/local/bin/restore

ENTRYPOINT ["/usr/local/bin/safeguard"]
