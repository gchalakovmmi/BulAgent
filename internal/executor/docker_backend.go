package executor

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	dockerimage "github.com/docker/docker/api/types/image"
	"github.com/docker/docker/client"
)

// DockerBackend is the ONLY file importing github.com/docker/docker/client.
// It contains Docker plumbing only — no business logic (§7.1).
// It cannot be verified in this build environment (no Docker); rely on
// deploy/validate.sh on the target host (§15).
type DockerBackend struct {
	cli     *client.Client
	image   string
	network string
}

func NewDockerBackend(image string) (*DockerBackend, error) {
	cli, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		return nil, fmt.Errorf("docker client: %w", err)
	}
	return &DockerBackend{cli: cli, image: image}, nil
}

func (d *DockerBackend) Name() string { return "docker" }

// SetNetwork puts agent containers on an isolated Docker network (§12).
func (d *DockerBackend) SetNetwork(n string) { d.network = n }

// SetImage pins the agent runtime image (§9.1).
func (d *DockerBackend) SetImage(i string) { d.image = i }

// CreateContainer pulls the image if needed, creates the container with the
// shared volume binds + workdir, applies resource limits and hardening
// (no-new-privileges, isolated network), then starts it.
func (d *DockerBackend) CreateContainer(spec ContainerSpec) (Container, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if d.image == "" {
		return Container{}, fmt.Errorf("docker backend has no agent image configured (AGENT_IMAGE)")
	}
	if err := d.ensureImage(ctx, d.image); err != nil {
		return Container{}, err
	}

	binds := []string{}
	for _, v := range spec.SharedVolumes {
		modes := "rw"
		if v.ReadOnly {
			modes = "ro"
		}
		binds = append(binds, v.HostPath+":"+v.ContainerPath+":"+modes)
	}
	if spec.Workdir != "" {
		binds = append(binds, spec.Workdir+":/workspace:rw")
	}

	env := []string{}
	for k, v := range spec.Env {
		env = append(env, k+"="+v)
	}

	resources := container.Resources{}
	if spec.CPUs > 0 {
		resources.NanoCPUs = int64(spec.CPUs * 1e9)
	}
	if spec.MemMB > 0 {
		resources.Memory = spec.MemMB * 1024 * 1024
	}

	hostCfg := &container.HostConfig{
		Binds:       binds,
		Resources:   resources,
		SecurityOpt: []string{"no-new-privileges"},
	}
	if d.network != "" {
		hostCfg.NetworkMode = container.NetworkMode(d.network)
	}

	name := spec.Name
	if name == "" {
		name = "bulagent-" + newExecID()
	}
	resp, err := d.cli.ContainerCreate(ctx, &container.Config{
		Image:      d.image,
		Cmd:        []string{"sleep", "infinity"},
		Env:        env,
		Labels:     map[string]string{"bulagent": "true"},
		WorkingDir: "/workspace",
	}, hostCfg, nil, nil, name)
	if err != nil {
		return Container{}, fmt.Errorf("container create: %w", err)
	}
	if err := d.cli.ContainerStart(ctx, resp.ID, container.StartOptions{}); err != nil {
		d.cli.ContainerRemove(context.Background(), resp.ID, container.RemoveOptions{Force: true})
		return Container{}, fmt.Errorf("container start: %w", err)
	}
	return Container{
		ID:         resp.ID,
		Name:       name,
		Backend:    "docker",
		BackendRef: resp.ID,
		Status:     "running",
		Workdir:    spec.Workdir,
		CreatedAt:  time.Now().Unix(),
	}, nil
}

func (d *DockerBackend) ensureImage(ctx context.Context, image string) error {
	_, _, err := d.cli.ImageInspectWithRaw(ctx, image)
	if err == nil {
		return nil
	}
	rc, err := d.cli.ImagePull(ctx, image, dockerimage.PullOptions{})
	if err != nil {
		return fmt.Errorf("image pull %s: %w", image, err)
	}
	defer rc.Close()
	_, _ = io.Copy(io.Discard, rc)
	return nil
}

func (d *DockerBackend) GetContainer(id string) (Container, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	insp, err := d.cli.ContainerInspect(ctx, id)
	if err != nil {
		return Container{}, err
	}
	status := "created"
	if insp.State != nil {
		if insp.State.Running {
			status = "running"
		} else if insp.State.Status != "" {
			status = insp.State.Status
		}
	}
	created, _ := strconv.ParseInt(strings.TrimSuffix(insp.Created, ""), 10, 64)
	return Container{
		ID:         insp.ID,
		Name:       strings.TrimPrefix(insp.Name, "/"),
		Backend:    "docker",
		BackendRef: insp.ID,
		Status:     status,
		Workdir:    "/workspace",
		CreatedAt:  created,
	}, nil
}

func (d *DockerBackend) ListContainers(userID string) ([]Container, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	list, err := d.cli.ContainerList(ctx, container.ListOptions{
		All:     true,
		Filters: filters.NewArgs(filters.Arg("label", "bulagent=true")),
	})
	if err != nil {
		return nil, err
	}
	var out []Container
	for _, c := range list {
		status := "created"
		if strings.Contains(strings.ToLower(c.Status), "up") {
			status = "running"
		}
		name := ""
		if len(c.Names) > 0 {
			name = strings.TrimPrefix(c.Names[0], "/")
		}
		workdir := ""
		for _, m := range c.Mounts {
			if m.Destination == "/workspace" {
				workdir = m.Source
			}
		}
		out = append(out, Container{
			ID:         c.ID,
			Name:       name,
			Backend:    "docker",
			BackendRef: c.ID,
			Status:     status,
			Workdir:    workdir,
			CreatedAt:  c.Created,
		})
	}
	return out, nil
}

func (d *DockerBackend) StartContainer(id string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return d.cli.ContainerStart(ctx, id, container.StartOptions{})
}

func (d *DockerBackend) StopContainer(id string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	timeout := 10
	return d.cli.ContainerStop(ctx, id, container.StopOptions{Timeout: &timeout})
}

func (d *DockerBackend) RemoveContainer(id string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return d.cli.ContainerRemove(ctx, id, container.RemoveOptions{Force: true})
}

// OpenAgentSession runs `docker exec -i <container> pi --mode rpc ...` and
// pipes JSONL over the exec stdio via pirpc.go (§7.1, §8).
func (d *DockerBackend) OpenAgentSession(c Container, opts AgentTurnOptions) (AgentSession, error) {
	conn, err := d.startDockerRPC(c.ID, opts)
	if err != nil {
		return nil, err
	}
	return openPiAgentSession(func() (*rpcConn, error) { return conn, nil }, opts.PiSessionID)
}

func (d *DockerBackend) startDockerRPC(containerID string, opts AgentTurnOptions) (*rpcConn, error) {
	args := []string{"exec", "-i", containerID, "pi", "--mode", "rpc"}
	if opts.PiSessionID != "" {
		args = append(args, "--session-id", opts.PiSessionID)
	}
	if opts.SessionDir != "" {
		args = append(args, "--session-dir", opts.SessionDir)
	}
	if opts.Model != "" {
		args = append(args, "--model", opts.Model)
	}
	if opts.SystemPromptAppend != "" {
		args = append(args, "--append-system-prompt", opts.SystemPromptAppend)
	}
	cmd := exec.Command("docker", args...)
	if opts.Cwd != "" {
		cmd.Dir = opts.Cwd
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("docker exec pi: %w", err)
	}
	return newRPCConn(stdin, stdout,
		func() {
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
		},
		func() {
			stdin.Close()
			_ = cmd.Wait()
		}), nil
}

func (d *DockerBackend) ReadFile(c Container, path string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", "exec", c.ID, "cat", "/workspace/"+path)
	return cmd.Output()
}

func (d *DockerBackend) ListDir(c Container, path string) ([]DirEntry, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", "exec", c.ID, "ls", "-A", "/workspace/"+path)
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var entries []DirEntry
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line != "" {
			entries = append(entries, DirEntry{Name: line})
		}
	}
	return entries, nil
}

// ExecInteractive opens `docker exec -it <container> <cmd>` with raw stdio
// pipes for the browser terminal (§12: the gateway is the only privileged
// component; the shell lives inside the sandboxed container).
func (d *DockerBackend) ExecInteractive(c Container, cmd []string) (io.ReadCloser, io.WriteCloser, error) {
	args := append([]string{"exec", "-it", c.ID}, cmd...)
	full := exec.Command("docker", args...)
	stdin, err := full.StdinPipe()
	if err != nil {
		return nil, nil, err
	}
	stdout, err := full.StdoutPipe()
	if err != nil {
		return nil, nil, err
	}
	full.Stderr = io.Discard
	if err := full.Start(); err != nil {
		return nil, nil, fmt.Errorf("docker exec: %w", err)
	}
	return stdout, stdin, nil
}

// ListModels runs the confirmed discovery call inside a live agent container.
func (d *DockerBackend) ListModels() ([]ModelInfo, error) {
	list, err := d.ListContainers("")
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, fmt.Errorf("no agent container to query for models")
	}
	return GetAvailableModels(context.Background(), func() (*rpcConn, error) {
		return d.startDockerRPC(list[0].ID, AgentTurnOptions{})
	})
}
