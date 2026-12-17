FROM docker.io/library/golang:1.27.5 AS build
# Lets scripts/prune.sh recognize unnamed leftovers of our builds.
LABEL github-runners.image=true
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /orchestrator ./cmd/orchestrator

# Runs as root, like the container it replaces: under rootless Podman that is
# the unprivileged host user who owns the engine socket.
FROM gcr.io/distroless/static-debian12
LABEL github-runners.image=true
COPY --from=build /orchestrator /orchestrator
ENTRYPOINT ["/orchestrator"]
