package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

// WorkRoot holds one work folder per docker tier job, at the same path on the
// host, in the orchestrator, and in the runner.
const WorkRoot = "/tmp/github-runners-work"

// Heartbeat is a file the service updates while it works. It is in WorkRoot
// because the host sees that folder too.
const Heartbeat = WorkRoot + "/heartbeat"

// StatusFile is where the service describes what it is doing.
const StatusFile = WorkRoot + "/status.json"

// stopSeconds lets a stopped runner empty its work folder.
const stopSeconds = 15

// State is the part of a container's life cycle that matters for scheduling.
type State int

const (
	// Running containers hold a slot. Unknown engine states count as running,
	// so that they cannot cause the limits to be exceeded.
	Running State = iota
	Created
	Exited
)

// Container is a runner container that this service started.
type Container struct {
	ID, Name, Repo, Tier string
	State                State
	Created              time.Time
}

// Engine runs containers through the Docker Engine API, which Podman also
// implements.
type Engine struct {
	api      *client.Client
	workRoot string
}

// NewEngine connects to a host such as "unix:///var/run/docker.sock".
func NewEngine(host string) (*Engine, error) {
	api, err := client.New(client.WithHost(host))
	if err != nil {
		return nil, err
	}
	return &Engine{api: api, workRoot: WorkRoot}, nil
}

// EnsureImage pulls an image unless it exists locally.
func (e *Engine) EnsureImage(ctx context.Context, image string) error {
	_, err := e.api.ImageInspect(ctx, image)
	if err == nil {
		return nil
	}
	if !errdefs.IsNotFound(err) {
		return fmt.Errorf("inspect image %s: %w", image, err)
	}
	pull, err := e.api.ImagePull(ctx, image, client.ImagePullOptions{})
	if err != nil {
		return fmt.Errorf("pull image %s: %w", image, err)
	}
	defer pull.Close()
	if err := pull.Wait(ctx); err != nil {
		return fmt.Errorf("pull image %s: %w", image, err)
	}
	return nil
}

// Start creates and starts a runner, leaving nothing behind if that fails.
func (e *Engine) Start(ctx context.Context, s Spec) error {
	if err := e.createNetwork(ctx, s.Name); err != nil {
		return fmt.Errorf("create network %s: %w", s.Name, err)
	}
	created, err := e.api.ContainerCreate(ctx, options(s))
	if err != nil {
		err = fmt.Errorf("create container %s: %w", s.Name, err)
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		return errors.Join(err, e.removeNetwork(cleanup, s.Name))
	}
	if _, err := e.api.ContainerStart(ctx, created.ID, client.ContainerStartOptions{}); err != nil {
		err = fmt.Errorf("start container %s: %w", s.Name, err)
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		return errors.Join(err, e.Remove(cleanup, Container{ID: created.ID, Name: s.Name}))
	}
	return nil
}

// List returns this service's containers, including stopped ones.
func (e *Engine) List(ctx context.Context) ([]Container, error) {
	result, err := e.api.ContainerList(ctx, client.ContainerListOptions{
		All:     true,
		Filters: client.Filters{}.Add("label", labelManagedBy+"="+managedBy),
	})
	if err != nil {
		return nil, fmt.Errorf("list containers: %w", err)
	}
	var out []Container
	for _, c := range result.Items {
		item := Container{
			ID: c.ID, Repo: c.Labels[labelRepo], Tier: c.Labels[labelTier],
			Created: time.Unix(c.Created, 0),
		}
		if len(c.Names) > 0 {
			item.Name = strings.TrimPrefix(c.Names[0], "/")
		}
		switch c.State {
		case "created", "initialized":
			item.State = Created
		case "exited", "stopped", "dead":
			item.State = Exited
		}
		out = append(out, item)
	}
	return out, nil
}

// Memory returns how many bytes a running container uses. Podman leaves the page
// cache out.
func (e *Engine) Memory(ctx context.Context, id string) (int64, error) {
	result, err := e.api.ContainerStats(ctx, id, client.ContainerStatsOptions{})
	if err != nil {
		return 0, fmt.Errorf("read stats: %w", err)
	}
	defer result.Body.Close()
	var stats container.StatsResponse
	if err := json.NewDecoder(result.Body).Decode(&stats); err != nil {
		return 0, fmt.Errorf("read stats: %w", err)
	}
	return int64(stats.MemoryStats.Usage), nil
}

// Result returns a finished container's exit code and its last log lines.
func (e *Engine) Result(ctx context.Context, id string, lines int) (int, string, error) {
	info, err := e.api.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil {
		return 0, "", fmt.Errorf("inspect container: %w", err)
	}
	code := 0
	if info.Container.State != nil {
		code = info.Container.State.ExitCode
	}
	logs, err := e.api.ContainerLogs(ctx, id, client.ContainerLogsOptions{
		ShowStdout: true, ShowStderr: true, Tail: strconv.Itoa(lines),
	})
	if err != nil {
		return code, "", fmt.Errorf("read logs: %w", err)
	}
	defer logs.Close()
	var out bytes.Buffer
	if _, err := stdcopy.StdCopy(&out, &out, logs); err != nil {
		return code, out.String(), fmt.Errorf("read logs: %w", err)
	}
	return code, out.String(), nil
}

// Remove deletes a container, stopping it first if necessary, the containers its
// job left behind, its network, and its work folder. The runner empties the folder itself,
// because its files belong to a user this process cannot act as.
//
// The container goes after the leftovers: while it exists, the caller sees it
// and tries again if something failed.
func (e *Engine) Remove(ctx context.Context, c Container) error {
	if c.State == Running {
		timeout := stopSeconds
		// The forced removal below also handles a failed stop.
		_, _ = e.api.ContainerStop(ctx, c.ID, client.ContainerStopOptions{Timeout: &timeout})
	}
	// Without a name, this would be the folder that holds every job's files.
	var workDir string
	if c.Name != "" {
		workDir = filepath.Join(e.workRoot, c.Name)
		if _, err := os.Stat(workDir); err != nil {
			workDir = "" // Only docker tier jobs have one.
		}
	}
	if workDir != "" {
		if err := e.removeLeftovers(ctx, c.ID, workDir); err != nil {
			return err
		}
	}
	_, err := e.api.ContainerRemove(ctx, c.ID, client.ContainerRemoveOptions{Force: true})
	if err != nil && !errdefs.IsNotFound(err) {
		return fmt.Errorf("remove container %s: %w", c.Name, err)
	}
	var problems error
	if c.Name != "" {
		problems = e.removeNetwork(ctx, c.Name)
	}
	if workDir != "" {
		if err := os.Remove(workDir); err != nil && !errors.Is(err, fs.ErrNotExist) {
			problems = errors.Join(problems, fmt.Errorf("remove work folder: %w", err))
		}
	}
	return problems
}

// removeLeftovers deletes containers that a docker tier job started and did not
// remove. They are recognized by a mount from the job's own work folder, so
// containers without such a mount stay.
func (e *Engine) removeLeftovers(ctx context.Context, runnerID, workDir string) error {
	result, err := e.api.ContainerList(ctx, client.ContainerListOptions{All: true})
	if err != nil {
		return fmt.Errorf("list leftover containers: %w", err)
	}
	for _, c := range result.Items {
		if c.ID == runnerID {
			continue
		}
		for _, m := range c.Mounts {
			if m.Source != workDir && !strings.HasPrefix(m.Source, workDir+"/") {
				continue
			}
			// Without this, Podman waits 10 seconds for each container to stop.
			_, _ = e.api.ContainerKill(ctx, c.ID, client.ContainerKillOptions{Signal: "KILL"})
			_, err := e.api.ContainerRemove(ctx, c.ID, client.ContainerRemoveOptions{Force: true})
			if err != nil && !errdefs.IsNotFound(err) {
				return fmt.Errorf("remove leftover container %s: %w", c.ID, err)
			}
			break
		}
	}
	return nil
}
