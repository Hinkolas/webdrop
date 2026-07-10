# syntax=docker/dockerfile:1

# Build natively on the build host and cross-compile for the target platform;
# emulating the Go compiler under QEMU would make multi-arch builds painfully
# slow for no benefit.
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
WORKDIR /src

ARG TARGETOS TARGETARCH VERSION=dev

COPY go.mod ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w -X main.version=$VERSION" -o /out/webdrop ./cmd/webdrop

# distroless/static: no shell, non-root user, CA certs included. There is no
# HEALTHCHECK for the same reason — point orchestrator probes at GET /healthz.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/webdrop /webdrop
EXPOSE 8080
ENTRYPOINT ["/webdrop"]
