FROM docker.io/library/golang:1.27.5 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /orchestrator ./cmd/orchestrator

# Runs as root, like the container it replaces: under rootless Podman that is
# the unprivileged host user who owns the engine socket.
FROM gcr.io/distroless/static-debian12
COPY --from=build /orchestrator /orchestrator
ENTRYPOINT ["/orchestrator"]
