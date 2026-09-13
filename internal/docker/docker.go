// Package docker is the Docker Adapter: the only place that talks to the
// Docker Engine for containers and images. It returns sanitized views instead
// of raw inspect JSON so that environment variables, host paths and other
// sensitive details never reach an agent by accident.
package docker

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/distribution/reference"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/client"
)

var ErrNotFound = errors.New("not found")

const (
	LabelComposeProject    = "com.docker.compose.project"
	LabelComposeService    = "com.docker.compose.service"
	LabelComposeWorkDir    = "com.docker.compose.project.working_dir"
	LabelComposeConfigFile = "com.docker.compose.project.config_files"
)

type Client struct {
	cli *client.Client
}

// New connects using the standard DOCKER_HOST / DOCKER_API_VERSION environment.
func New() (*Client, error) {
	cli, err := client.New(client.FromEnv)
	if err != nil {
		return nil, err
	}
	return &Client{cli: cli}, nil
}

func (c *Client) Close() error { return c.cli.Close() }

func wrap(err error) error {
	if err == nil {
		return nil
	}
	if cerrdefs.IsNotFound(err) {
		return fmt.Errorf("%w: %v", ErrNotFound, err)
	}
	return err
}

// --- sanitized views -------------------------------------------------------

type PortMapping struct {
	HostIP        string `json:"host_ip,omitempty"`
	HostPort      int    `json:"host_port,omitempty"`
	ContainerPort int    `json:"container_port"`
	Protocol      string `json:"protocol"`
}

type ContainerSummary struct {
	ID             string            `json:"id"`
	Name           string            `json:"name"`
	Image          string            `json:"image"`
	ImageID        string            `json:"image_id"`
	State          string            `json:"state"`
	Status         string            `json:"status"`
	Health         string            `json:"health,omitempty"`
	Created        time.Time         `json:"created"`
	Ports          []PortMapping     `json:"ports"`
	ComposeProject string            `json:"compose_project,omitempty"`
	ComposeService string            `json:"compose_service,omitempty"`
	Labels         map[string]string `json:"labels,omitempty"`
}

type NetworkInfo struct {
	Name      string   `json:"name"`
	IPAddress string   `json:"ip_address,omitempty"`
	Aliases   []string `json:"aliases,omitempty"`
}

type MountInfo struct {
	Type        string `json:"type"`
	Name        string `json:"name,omitempty"`   // volume name for volume mounts (kept for agents)
	Source      string `json:"source,omitempty"` // host path / volume data dir; stripped for agents
	Destination string `json:"destination"`
	RW          bool   `json:"rw"`
}

type ContainerDetail struct {
	ContainerSummary
	Command       string        `json:"command"`
	WorkingDir    string        `json:"working_dir,omitempty"`
	RestartPolicy string        `json:"restart_policy"`
	RestartCount  int           `json:"restart_count"`
	StartedAt     *time.Time    `json:"started_at,omitempty"`
	FinishedAt    *time.Time    `json:"finished_at,omitempty"`
	ExitCode      int           `json:"exit_code"`
	Platform      string        `json:"platform,omitempty"`
	Privileged    bool          `json:"privileged"`
	TTY           bool          `json:"tty"`
	Networks      []NetworkInfo `json:"networks"`
	Mounts        []MountInfo   `json:"mounts"`
	EnvKeys       []string      `json:"env_keys,omitempty"` // names only, never values; stripped for agents
}

// Redact strips everything an agent must not learn: host paths, non-compose
// labels and environment variable names.
func (d *ContainerDetail) Redact() *ContainerDetail {
	out := *d
	out.Labels = composeLabels(d.Labels)
	out.EnvKeys = nil
	out.Mounts = make([]MountInfo, len(d.Mounts))
	for i, m := range d.Mounts {
		m.Source = ""
		out.Mounts[i] = m
	}
	return &out
}

func (s *ContainerSummary) Redact() *ContainerSummary {
	out := *s
	out.Labels = composeLabels(s.Labels)
	return &out
}

func composeLabels(in map[string]string) map[string]string {
	out := map[string]string{}
	for _, k := range []string{LabelComposeProject, LabelComposeService} {
		if v, ok := in[k]; ok {
			out[k] = v
		}
	}
	return out
}

func summaryFrom(c container.Summary) ContainerSummary {
	name := ""
	if len(c.Names) > 0 {
		name = strings.TrimPrefix(c.Names[0], "/")
	}
	s := ContainerSummary{
		ID:      c.ID,
		Name:    name,
		Image:   c.Image,
		ImageID: c.ImageID,
		State:   string(c.State),
		Status:  c.Status,
		Created: time.Unix(c.Created, 0),
		Ports:   []PortMapping{},
		Labels:  c.Labels,
	}
	if c.Health != nil && c.Health.Status != "" && c.Health.Status != container.NoHealthcheck {
		s.Health = string(c.Health.Status)
	}
	s.ComposeProject = c.Labels[LabelComposeProject]
	s.ComposeService = c.Labels[LabelComposeService]
	for _, p := range c.Ports {
		pm := PortMapping{ContainerPort: int(p.PrivatePort), HostPort: int(p.PublicPort), Protocol: p.Type}
		if p.IP.IsValid() {
			pm.HostIP = p.IP.String()
		}
		s.Ports = append(s.Ports, pm)
	}
	sort.Slice(s.Ports, func(i, j int) bool { return s.Ports[i].ContainerPort < s.Ports[j].ContainerPort })
	return s
}

// ListContainers returns all containers (including stopped ones).
func (c *Client) ListContainers(ctx context.Context) ([]ContainerSummary, error) {
	res, err := c.cli.ContainerList(ctx, client.ContainerListOptions{All: true})
	if err != nil {
		return nil, wrap(err)
	}
	out := make([]ContainerSummary, 0, len(res.Items))
	for _, it := range res.Items {
		out = append(out, summaryFrom(it))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// InspectContainer resolves an ID or name and returns the sanitized detail.
func (c *Client) InspectContainer(ctx context.Context, idOrName string) (*ContainerDetail, error) {
	res, err := c.cli.ContainerInspect(ctx, idOrName, client.ContainerInspectOptions{})
	if err != nil {
		return nil, wrap(err)
	}
	ci := res.Container
	d := &ContainerDetail{
		ContainerSummary: ContainerSummary{
			ID:     ci.ID,
			Name:   strings.TrimPrefix(ci.Name, "/"),
			Ports:  []PortMapping{},
			Labels: map[string]string{},
		},
		RestartCount: ci.RestartCount,
		Platform:     ci.Platform,
		Networks:     []NetworkInfo{},
		Mounts:       []MountInfo{},
	}
	if t, err := time.Parse(time.RFC3339Nano, ci.Created); err == nil {
		d.Created = t
	}
	if ci.Config != nil {
		d.Image = ci.Config.Image
		d.Labels = ci.Config.Labels
		d.ComposeProject = ci.Config.Labels[LabelComposeProject]
		d.ComposeService = ci.Config.Labels[LabelComposeService]
		d.WorkingDir = ci.Config.WorkingDir
		d.TTY = ci.Config.Tty
		d.Command = strings.Join(append(append([]string{}, ci.Config.Entrypoint...), ci.Config.Cmd...), " ")
		for _, e := range ci.Config.Env {
			if k, _, ok := strings.Cut(e, "="); ok {
				d.EnvKeys = append(d.EnvKeys, k)
			}
		}
		sort.Strings(d.EnvKeys)
	}
	d.ImageID = ci.Image
	if ci.State != nil {
		d.State = string(ci.State.Status)
		d.ExitCode = ci.State.ExitCode
		d.StartedAt = parseDockerTime(ci.State.StartedAt)
		d.FinishedAt = parseDockerTime(ci.State.FinishedAt)
		if ci.State.Health != nil && ci.State.Health.Status != "" && ci.State.Health.Status != container.NoHealthcheck {
			d.Health = string(ci.State.Health.Status)
		}
		d.Status = d.State
		if ci.State.Running && d.StartedAt != nil {
			d.Status = "Up " + humanDuration(time.Since(*d.StartedAt))
		} else if ci.State.Status == container.StateExited {
			d.Status = fmt.Sprintf("Exited (%d)", ci.State.ExitCode)
		}
	}
	if ci.HostConfig != nil {
		d.RestartPolicy = string(ci.HostConfig.RestartPolicy.Name)
		d.Privileged = ci.HostConfig.Privileged
	}
	if ci.NetworkSettings != nil {
		for port, bindings := range ci.NetworkSettings.Ports {
			cp := int(port.Num())
			if len(bindings) == 0 {
				d.Ports = append(d.Ports, PortMapping{ContainerPort: cp, Protocol: string(port.Proto())})
				continue
			}
			for _, b := range bindings {
				pm := PortMapping{ContainerPort: cp, Protocol: string(port.Proto())}
				if b.HostIP.IsValid() {
					pm.HostIP = b.HostIP.String()
				}
				fmt.Sscanf(b.HostPort, "%d", &pm.HostPort)
				d.Ports = append(d.Ports, pm)
			}
		}
		sort.Slice(d.Ports, func(i, j int) bool { return d.Ports[i].ContainerPort < d.Ports[j].ContainerPort })
		for name, ep := range ci.NetworkSettings.Networks {
			ni := NetworkInfo{Name: name, Aliases: ep.Aliases}
			if ep.IPAddress.IsValid() {
				ni.IPAddress = ep.IPAddress.String()
			}
			d.Networks = append(d.Networks, ni)
		}
		sort.Slice(d.Networks, func(i, j int) bool { return d.Networks[i].Name < d.Networks[j].Name })
	}
	for _, m := range ci.Mounts {
		d.Mounts = append(d.Mounts, MountInfo{Type: string(m.Type), Name: m.Name, Source: m.Source, Destination: m.Destination, RW: m.RW})
	}
	return d, nil
}

func parseDockerTime(s string) *time.Time {
	if s == "" || strings.HasPrefix(s, "0001-01-01") {
		return nil
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return nil
	}
	return &t
}

func humanDuration(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d seconds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d minutes", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d hours", int(d.Hours()))
	default:
		return fmt.Sprintf("%d days", int(d.Hours()/24))
	}
}

// --- lifecycle -------------------------------------------------------------

func (c *Client) StartContainer(ctx context.Context, id string) error {
	_, err := c.cli.ContainerStart(ctx, id, client.ContainerStartOptions{})
	return wrap(err)
}

func (c *Client) StopContainer(ctx context.Context, id string, timeoutSec int) error {
	opts := client.ContainerStopOptions{}
	if timeoutSec > 0 {
		opts.Timeout = &timeoutSec
	}
	_, err := c.cli.ContainerStop(ctx, id, opts)
	return wrap(err)
}

func (c *Client) RestartContainer(ctx context.Context, id string, timeoutSec int) error {
	opts := client.ContainerRestartOptions{}
	if timeoutSec > 0 {
		opts.Timeout = &timeoutSec
	}
	_, err := c.cli.ContainerRestart(ctx, id, opts)
	return wrap(err)
}

func (c *Client) RemoveContainer(ctx context.Context, id string, force, volumes bool) error {
	_, err := c.cli.ContainerRemove(ctx, id, client.ContainerRemoveOptions{Force: force, RemoveVolumes: volumes})
	return wrap(err)
}

// --- logs ------------------------------------------------------------------

type LogOptions struct {
	Tail       int
	Since      time.Duration // 0 = from the beginning (subject to Tail)
	Follow     bool
	Timestamps bool
}

// Logs returns a plain-text stream. Docker multiplexes stdout/stderr for
// non-TTY containers; stdcopy demultiplexes it into one ordered text stream.
func (c *Client) Logs(ctx context.Context, id string, o LogOptions) (io.ReadCloser, error) {
	insp, err := c.cli.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil {
		return nil, wrap(err)
	}
	opts := client.ContainerLogsOptions{ShowStdout: true, ShowStderr: true, Follow: o.Follow, Timestamps: o.Timestamps}
	if o.Tail > 0 {
		opts.Tail = fmt.Sprint(o.Tail)
	}
	if o.Since > 0 {
		opts.Since = time.Now().Add(-o.Since).Format(time.RFC3339Nano)
	}
	raw, err := c.cli.ContainerLogs(ctx, id, opts)
	if err != nil {
		return nil, wrap(err)
	}
	if insp.Container.Config != nil && insp.Container.Config.Tty {
		return raw, nil
	}
	pr, pw := io.Pipe()
	go func() {
		_, err := stdcopy.StdCopy(pw, pw, raw)
		raw.Close()
		pw.CloseWithError(err)
	}()
	return &pipeCloser{pr, raw}, nil
}

type pipeCloser struct {
	*io.PipeReader
	raw io.Closer
}

func (p *pipeCloser) Close() error {
	p.raw.Close()
	return p.PipeReader.Close()
}

// --- stats -----------------------------------------------------------------

type ContainerStats struct {
	ID            string    `json:"id"`
	Read          time.Time `json:"read"`
	CPUPercent    float64   `json:"cpu_percent"`
	OnlineCPUs    int       `json:"online_cpus"`
	MemoryUsage   uint64    `json:"memory_usage"`
	MemoryLimit   uint64    `json:"memory_limit"`
	MemoryPercent float64   `json:"memory_percent"`
	NetRx         uint64    `json:"net_rx"`
	NetTx         uint64    `json:"net_tx"`
	BlockRead     uint64    `json:"block_read"`
	BlockWrite    uint64    `json:"block_write"`
	PIDs          uint64    `json:"pids"`
}

// Stats takes a single sample (with the previous sample for CPU deltas).
func (c *Client) Stats(ctx context.Context, id string) (*ContainerStats, error) {
	res, err := c.cli.ContainerStats(ctx, id, client.ContainerStatsOptions{Stream: false, IncludePreviousSample: true})
	if err != nil {
		return nil, wrap(err)
	}
	defer res.Body.Close()
	var sr container.StatsResponse
	if err := decodeJSON(res.Body, &sr); err != nil {
		return nil, err
	}
	st := &ContainerStats{ID: id, Read: sr.Read, MemoryLimit: sr.MemoryStats.Limit, PIDs: sr.PidsStats.Current, OnlineCPUs: int(sr.CPUStats.OnlineCPUs)}
	// cgroup v2 reports cache in "inactive_file"; subtract it like `docker stats` does.
	st.MemoryUsage = sr.MemoryStats.Usage
	if v, ok := sr.MemoryStats.Stats["inactive_file"]; ok && v < st.MemoryUsage {
		st.MemoryUsage -= v
	}
	if st.MemoryLimit > 0 {
		st.MemoryPercent = float64(st.MemoryUsage) / float64(st.MemoryLimit) * 100
	}
	cpuDelta := float64(sr.CPUStats.CPUUsage.TotalUsage) - float64(sr.PreCPUStats.CPUUsage.TotalUsage)
	sysDelta := float64(sr.CPUStats.SystemUsage) - float64(sr.PreCPUStats.SystemUsage)
	cpus := float64(sr.CPUStats.OnlineCPUs)
	if cpus == 0 {
		cpus = float64(len(sr.CPUStats.CPUUsage.PercpuUsage))
	}
	if cpuDelta > 0 && sysDelta > 0 {
		st.CPUPercent = cpuDelta / sysDelta * cpus * 100
	}
	for _, n := range sr.Networks {
		st.NetRx += n.RxBytes
		st.NetTx += n.TxBytes
	}
	for _, b := range sr.BlkioStats.IoServiceBytesRecursive {
		switch strings.ToLower(b.Op) {
		case "read":
			st.BlockRead += b.Value
		case "write":
			st.BlockWrite += b.Value
		}
	}
	return st, nil
}

// --- exec ------------------------------------------------------------------

type ExecOptions struct {
	Cmd        []string
	WorkingDir string
	User       string
	Timeout    time.Duration
	MaxOutput  int // bytes per stream
}

type ExecResult struct {
	ExitCode   int    `json:"exit_code"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	Truncated  bool   `json:"truncated"`
	TimedOut   bool   `json:"timed_out"`
	DurationMS int64  `json:"duration_ms"`
}

// Exec runs a single non-interactive command with a hard timeout and bounded
// output. Interactive TTY sessions are intentionally unsupported.
func (c *Client) Exec(ctx context.Context, id string, o ExecOptions) (*ExecResult, error) {
	if o.Timeout <= 0 {
		o.Timeout = 30 * time.Second
	}
	if o.MaxOutput <= 0 {
		o.MaxOutput = 64 * 1024
	}
	start := time.Now()
	created, err := c.cli.ExecCreate(ctx, id, client.ExecCreateOptions{
		AttachStdout: true, AttachStderr: true, Cmd: o.Cmd, WorkingDir: o.WorkingDir, User: o.User,
	})
	if err != nil {
		return nil, wrap(err)
	}
	execCtx, cancel := context.WithTimeout(ctx, o.Timeout)
	defer cancel()
	att, err := c.cli.ExecAttach(execCtx, created.ID, client.ExecAttachOptions{})
	if err != nil {
		return nil, wrap(err)
	}
	defer att.Close()
	stdout := &limitedBuffer{max: o.MaxOutput}
	stderr := &limitedBuffer{max: o.MaxOutput}
	done := make(chan error, 1)
	go func() {
		_, err := stdcopy.StdCopy(stdout, stderr, att.Reader)
		done <- err
	}()
	res := &ExecResult{}
	select {
	case <-execCtx.Done():
		res.TimedOut = true
		res.ExitCode = -1
	case err := <-done:
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		insp, err := c.cli.ExecInspect(ctx, created.ID, client.ExecInspectOptions{})
		if err != nil {
			return nil, wrap(err)
		}
		res.ExitCode = insp.ExitCode
	}
	res.Stdout = stdout.String()
	res.Stderr = stderr.String()
	res.Truncated = stdout.truncated || stderr.truncated
	res.DurationMS = time.Since(start).Milliseconds()
	return res, nil
}

type limitedBuffer struct {
	mu        sync.Mutex
	buf       strings.Builder
	max       int
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	room := b.max - b.buf.Len()
	if room <= 0 {
		b.truncated = true
		return len(p), nil
	}
	if len(p) > room {
		b.buf.Write(p[:room])
		b.truncated = true
		return len(p), nil
	}
	b.buf.Write(p)
	return len(p), nil
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// --- images ----------------------------------------------------------------

type ImageSummary struct {
	ID           string    `json:"id"`
	RepoTags     []string  `json:"repo_tags"`
	RepoDigests  []string  `json:"repo_digests"`
	Repositories []string  `json:"repositories"` // normalized repository names (docker.io/library/nginx)
	Size         int64     `json:"size"`
	Created      time.Time `json:"created"`
	Containers   int64     `json:"containers"`
}

type ImageDetail struct {
	ImageSummary
	Architecture string            `json:"architecture"`
	OS           string            `json:"os"`
	Labels       map[string]string `json:"labels,omitempty"`
}

// NormalizeRepo turns any image reference into its canonical repository name
// ("nginx:1.25" -> "docker.io/library/nginx").
func NormalizeRepo(ref string) (string, error) {
	named, err := reference.ParseNormalizedNamed(ref)
	if err != nil {
		return "", err
	}
	return named.Name(), nil
}

// FamiliarRepo is the short display form of a canonical repository name.
func FamiliarRepo(repo string) string {
	named, err := reference.ParseNormalizedNamed(repo)
	if err != nil {
		return repo
	}
	return reference.FamiliarName(named)
}

func reposOf(tags []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, t := range tags {
		if t == "<none>:<none>" {
			continue
		}
		if r, err := NormalizeRepo(t); err == nil && !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	sort.Strings(out)
	return out
}

func imageSummaryFrom(im image.Summary) ImageSummary {
	tags := im.RepoTags
	if tags == nil {
		tags = []string{}
	}
	digests := im.RepoDigests
	if digests == nil {
		digests = []string{}
	}
	repos := reposOf(tags)
	if len(repos) == 0 {
		repos = reposOf(stripDigest(digests))
	}
	if repos == nil {
		repos = []string{}
	}
	return ImageSummary{ID: im.ID, RepoTags: tags, RepoDigests: digests, Repositories: repos, Size: im.Size, Created: time.Unix(im.Created, 0), Containers: im.Containers}
}

func stripDigest(digests []string) []string {
	out := make([]string, 0, len(digests))
	for _, d := range digests {
		if name, _, ok := strings.Cut(d, "@"); ok {
			out = append(out, name)
		}
	}
	return out
}

func (c *Client) ListImages(ctx context.Context) ([]ImageSummary, error) {
	res, err := c.cli.ImageList(ctx, client.ImageListOptions{})
	if err != nil {
		return nil, wrap(err)
	}
	out := make([]ImageSummary, 0, len(res.Items))
	for _, it := range res.Items {
		out = append(out, imageSummaryFrom(it))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	return out, nil
}

func (c *Client) InspectImage(ctx context.Context, ref string) (*ImageDetail, error) {
	res, err := c.cli.ImageInspect(ctx, ref)
	if err != nil {
		return nil, wrap(err)
	}
	d := &ImageDetail{Architecture: res.Architecture, OS: res.Os}
	d.ID = res.ID
	d.RepoTags = res.RepoTags
	if d.RepoTags == nil {
		d.RepoTags = []string{}
	}
	d.RepoDigests = res.RepoDigests
	if d.RepoDigests == nil {
		d.RepoDigests = []string{}
	}
	d.Repositories = reposOf(d.RepoTags)
	if len(d.Repositories) == 0 {
		d.Repositories = reposOf(stripDigest(d.RepoDigests))
	}
	if d.Repositories == nil {
		d.Repositories = []string{}
	}
	d.Size = res.Size
	if t, err := time.Parse(time.RFC3339Nano, res.Created); err == nil {
		d.Created = t
	}
	if res.Config != nil {
		d.Labels = res.Config.Labels
	}
	return d, nil
}

type PullResult struct {
	Ref     string `json:"ref"`
	ImageID string `json:"image_id,omitempty"`
	Status  string `json:"status"`
}

// PullImage pulls ref and waits for completion, returning the final status line.
func (c *Client) PullImage(ctx context.Context, ref string) (*PullResult, error) {
	resp, err := c.cli.ImagePull(ctx, ref, client.ImagePullOptions{})
	if err != nil {
		return nil, wrap(err)
	}
	defer resp.Close()
	last := ""
	for msg, err := range resp.JSONMessages(ctx) {
		if err != nil {
			return nil, err
		}
		if msg.Error != nil {
			return nil, errors.New(msg.Error.Message)
		}
		if msg.Status != "" {
			last = msg.Status
		}
	}
	res := &PullResult{Ref: ref, Status: last}
	if d, err := c.InspectImage(ctx, ref); err == nil {
		res.ImageID = d.ID
	}
	return res, nil
}

// RemoveImage deletes an image reference or ID and returns what was untagged/deleted.
func (c *Client) RemoveImage(ctx context.Context, ref string, force bool) ([]string, error) {
	res, err := c.cli.ImageRemove(ctx, ref, client.ImageRemoveOptions{Force: force})
	if err != nil {
		return nil, wrap(err)
	}
	var out []string
	for _, it := range res.Items {
		if it.Untagged != "" {
			out = append(out, "untagged: "+it.Untagged)
		}
		if it.Deleted != "" {
			out = append(out, "deleted: "+it.Deleted)
		}
	}
	return out, nil
}

// --- host ------------------------------------------------------------------

type HostInfo struct {
	Name              string `json:"name"`
	ServerVersion     string `json:"server_version"`
	OperatingSystem   string `json:"operating_system"`
	KernelVersion     string `json:"kernel_version"`
	Architecture      string `json:"architecture"`
	NCPU              int    `json:"ncpu"`
	MemTotal          int64  `json:"mem_total"`
	Containers        int    `json:"containers"`
	ContainersRunning int    `json:"containers_running"`
	Images            int    `json:"images"`
}

func (c *Client) Info(ctx context.Context) (*HostInfo, error) {
	res, err := c.cli.Info(ctx, client.InfoOptions{})
	if err != nil {
		return nil, wrap(err)
	}
	i := res.Info
	return &HostInfo{Name: i.Name, ServerVersion: i.ServerVersion, OperatingSystem: i.OperatingSystem, KernelVersion: i.KernelVersion,
		Architecture: i.Architecture, NCPU: i.NCPU, MemTotal: i.MemTotal, Containers: i.Containers, ContainersRunning: i.ContainersRunning, Images: i.Images}, nil
}

func (c *Client) Ping(ctx context.Context) error {
	_, err := c.cli.Ping(ctx, client.PingOptions{})
	return err
}

// ReadLines is a small helper for tests and the compose log merger.
func ReadLines(r io.Reader, fn func(string)) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		fn(sc.Text())
	}
	return sc.Err()
}

// LogDuration is time.Duration; ParseLogDuration accepts "10m", "2h", "1d".
type LogDuration = time.Duration

func ParseLogDuration(s string) LogDuration {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	if strings.HasSuffix(s, "d") {
		var n int
		if _, err := fmt.Sscanf(s, "%dd", &n); err == nil {
			return time.Duration(n) * 24 * time.Hour
		}
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0
	}
	return d
}
