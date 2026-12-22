FROM --platform=$BUILDPLATFORM golang:1.27.1-bookworm AS build

ARG TARGETOS TARGETARCH VERSION=dev
WORKDIR /app
COPY go.mod ./
COPY cmd/ cmd/
COPY internal/ internal/
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w -X main.version=$VERSION" -o /out/runsecrets ./cmd/runsecrets

# The image only carries the static binary for COPY --from and image mounts.
FROM scratch

COPY --from=build /out/runsecrets /runsecrets
USER 1000:1000
ENTRYPOINT ["/runsecrets"]
