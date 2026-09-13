// Package compose is the Compose Adapter. Projects are discovered from Docker
// labels; "managed" projects additionally have their compose.yaml stored by
// DockGate so that pull/up/recreate/down can run as fixed, program-assembled
// `docker compose` commands. Agents never supply CLI arguments.
package compose

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/self/dockgate/internal/docker"
	"github.com/self/dockgate/internal/model"
	"github.com/self/dockgate/internal/store"
)

var (
	ErrNotFound    = errors.New("compose project not found")
	ErrNotManaged  = errors.New("compose project is not managed by DockGate; import its compose file first")
	ErrInvalidName = errors.New("invalid compose project name (use lowercase letters, digits, '-' and '_')")
	nameRe         = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
)

type Adapter struct {
	docker  *docker.Client
	store   *store.Store
	dataDir string // directory holding one sub-directory per managed project
	bin     string // docker CLI binary ("docker")
}

func New(d *docker.Client, s *store.Store, dataDir, bin string) *Adapter {
	if bin == "" {
		bin = "docker"
	}
	return &Adapter{docker: d, store: s, dataDir: dataDir, bin: bin}
}

// ValidName reports whether name is an acceptable compose project name.
func ValidName(name string) bool { return nameRe.MatchString(name) }

// --- views -----------------------------------------------------------------

// ContainerInfo is a project container; Detail is filled by Get (not List)
// so the project page can show ports, mounts and networks per service.
type ContainerInfo struct {
	docker.ContainerSummary
	Detail *docker.ContainerDetail `json:"detail,omitempty"`
}

type ServiceView struct {
	Name       string          `json:"name"`
	Containers []ContainerInfo `json:"containers"`
}

type ProjectView struct {
	Name        string        `json:"name"`
	Managed     bool          `json:"managed"`
	WorkingDir  string        `json:"working_dir,omitempty"`  // from labels; stripped for agents
	ConfigFiles string        `json:"config_files,omitempty"` // from labels; stripped for agents
	Services    []ServiceView `json:"services"`
	Total       int           `json:"total"`
	Running     int           `json:"running"`
	Status      string        `json:"status"` // running | partial | stopped | empty
	UpdatedAt   *time.Time    `json:"updated_at,omitempty"`
}

// Redact removes host-side details before the view is handed to an agent.
func (p *ProjectView) Redact() *ProjectView {
	out := *p
	out.WorkingDir, out.ConfigFiles = "", ""
	out.Services = make([]ServiceView, len(p.Services))
	for i, s := range p.Services {
		cs := make([]ContainerInfo, len(s.Containers))
		for j, c := range s.Containers {
			cs[j] = ContainerInfo{ContainerSummary: *c.Redact()}
			if c.Detail != nil {
				cs[j].Detail = c.Detail.Redact()
			}
		}
		out.Services[i] = ServiceView{Name: s.Name, Containers: cs}
	}
	return &out
}

// List merges label-discovered projects with managed ones (a managed project
// whose containers are all gone still appears, with zero services).
func (a *Adapter) List(ctx context.Context) ([]ProjectView, error) {
	containers, err := a.docker.ListContainers(ctx)
	if err != nil {
		return nil, err
	}
	byProject := map[string]*ProjectView{}
	for _, c := range containers {
		if c.ComposeProject == "" {
			continue
		}
		p := byProject[c.ComposeProject]
		if p == nil {
			p = &ProjectView{Name: c.ComposeProject, WorkingDir: c.Labels[docker.LabelComposeWorkDir], ConfigFiles: c.Labels[docker.LabelComposeConfigFile]}
			byProject[c.ComposeProject] = p
		}
		addContainer(p, c)
	}
	managed, err := a.store.ListComposeProjects(ctx)
	if err != nil {
		return nil, err
	}
	for _, m := range managed {
		p := byProject[m.Name]
		if p == nil {
			p = &ProjectView{Name: m.Name}
			byProject[m.Name] = p
		}
		p.Managed = true
		t := m.UpdatedAt
		p.UpdatedAt = &t
	}
	out := make([]ProjectView, 0, len(byProject))
	for _, p := range byProject {
		finalize(p)
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func addContainer(p *ProjectView, c docker.ContainerSummary) {
	svc := c.ComposeService
	for i := range p.Services {
		if p.Services[i].Name == svc {
			p.Services[i].Containers = append(p.Services[i].Containers, ContainerInfo{ContainerSummary: c})
			return
		}
	}
	p.Services = append(p.Services, ServiceView{Name: svc, Containers: []ContainerInfo{{ContainerSummary: c}}})
}

func finalize(p *ProjectView) {
	if p.Services == nil {
		p.Services = []ServiceView{}
	}
	sort.Slice(p.Services, func(i, j int) bool { return p.Services[i].Name < p.Services[j].Name })
	for _, s := range p.Services {
		for _, c := range s.Containers {
			p.Total++
			if c.State == "running" {
				p.Running++
			}
		}
	}
	switch {
	case p.Total == 0:
		p.Status = "empty"
	case p.Running == p.Total:
		p.Status = "running"
	case p.Running == 0:
		p.Status = "stopped"
	default:
		p.Status = "partial"
	}
}

// Get returns one project or ErrNotFound. Unlike List it also inspects each
// container so the view carries ports, mounts, networks and restart policy.
func (a *Adapter) Get(ctx context.Context, name string) (*ProjectView, error) {
	all, err := a.List(ctx)
	if err != nil {
		return nil, err
	}
	for i := range all {
		if all[i].Name != name {
			continue
		}
		p := &all[i]
		for si := range p.Services {
			for ci := range p.Services[si].Containers {
				if d, err := a.docker.InspectContainer(ctx, p.Services[si].Containers[ci].ID); err == nil {
					p.Services[si].Containers[ci].Detail = d
				}
			}
		}
		return p, nil
	}
	return nil, ErrNotFound
}

// Containers returns the project's containers ordered by creation time.
func (a *Adapter) Containers(ctx context.Context, name string) ([]docker.ContainerSummary, error) {
	p, err := a.Get(ctx, name)
	if err != nil {
		return nil, err
	}
	var out []docker.ContainerSummary
	for _, s := range p.Services {
		for _, c := range s.Containers {
			out = append(out, c.ContainerSummary)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.Before(out[j].Created) })
	return out, nil
}

// --- container-level operations (work for external and managed projects) -----

// Start starts every container of the project in creation order.
func (a *Adapter) Start(ctx context.Context, name string) error {
	cs, err := a.Containers(ctx, name)
	if err != nil {
		return err
	}
	for _, c := range cs {
		if c.State != "running" {
			if err := a.docker.StartContainer(ctx, c.ID); err != nil {
				return fmt.Errorf("start %s: %w", c.Name, err)
			}
		}
	}
	return nil
}

// Stop stops every running container, newest first (rough dependency order).
func (a *Adapter) Stop(ctx context.Context, name string) error {
	cs, err := a.Containers(ctx, name)
	if err != nil {
		return err
	}
	for i := len(cs) - 1; i >= 0; i-- {
		if cs[i].State == "running" {
			if err := a.docker.StopContainer(ctx, cs[i].ID, 0); err != nil {
				return fmt.Errorf("stop %s: %w", cs[i].Name, err)
			}
		}
	}
	return nil
}

func (a *Adapter) Restart(ctx context.Context, name string) error {
	if err := a.Stop(ctx, name); err != nil {
		return err
	}
	return a.Start(ctx, name)
}

// Logs merges the logs of all project containers, prefixing each line with
// the service name, like `docker compose logs`.
func (a *Adapter) Logs(ctx context.Context, name string, o docker.LogOptions) (io.ReadCloser, error) {
	cs, err := a.Containers(ctx, name)
	if err != nil {
		return nil, err
	}
	pr, pw := io.Pipe()
	var mu sync.Mutex
	var wg sync.WaitGroup
	var readers []io.Closer
	for _, c := range cs {
		r, err := a.docker.Logs(ctx, c.ID, o)
		if err != nil {
			continue
		}
		readers = append(readers, r)
		prefix := "[" + c.ComposeService + "] "
		wg.Add(1)
		go func(r io.ReadCloser) {
			defer wg.Done()
			_ = docker.ReadLines(r, func(line string) {
				mu.Lock()
				_, _ = io.WriteString(pw, prefix+line+"\n")
				mu.Unlock()
			})
		}(r)
	}
	go func() {
		wg.Wait()
		pw.Close()
	}()
	return &multiCloser{PipeReader: pr, closers: readers}, nil
}

type multiCloser struct {
	*io.PipeReader
	closers []io.Closer
}

func (m *multiCloser) Close() error {
	for _, c := range m.closers {
		c.Close()
	}
	return m.PipeReader.Close()
}

// --- managed projects --------------------------------------------------------

func (a *Adapter) projectDir(name string) string { return filepath.Join(a.dataDir, name) }

// Save stores (imports or updates) a managed project definition on disk and in
// the database. The compose file is validated with `docker compose config`.
func (a *Adapter) Save(ctx context.Context, name, composeYAML, envFile string) (*model.ComposeProject, error) {
	if !ValidName(name) {
		return nil, ErrInvalidName
	}
	if strings.TrimSpace(composeYAML) == "" {
		return nil, errors.New("compose file is empty")
	}
	dir := a.projectDir(name)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "compose.yaml"), []byte(composeYAML), 0o640); err != nil {
		return nil, err
	}
	envPath := filepath.Join(dir, ".env")
	if strings.TrimSpace(envFile) == "" {
		_ = os.Remove(envPath)
	} else if err := os.WriteFile(envPath, []byte(envFile), 0o600); err != nil {
		return nil, err
	}
	if out, err := a.runCompose(ctx, name, 60*time.Second, "config", "--quiet"); err != nil {
		return nil, fmt.Errorf("compose file validation failed: %s", strings.TrimSpace(out))
	}
	now := time.Now()
	p := &model.ComposeProject{Name: name, ComposeYAML: composeYAML, EnvFile: envFile, WorkDir: dir, CreatedAt: now, UpdatedAt: now}
	if existing, err := a.store.GetComposeProject(ctx, name); err == nil {
		p.CreatedAt = existing.CreatedAt
	}
	if err := a.store.UpsertComposeProject(ctx, p); err != nil {
		return nil, err
	}
	return p, nil
}

// Managed returns the stored definition of a managed project.
func (a *Adapter) Managed(ctx context.Context, name string) (*model.ComposeProject, error) {
	p, err := a.store.GetComposeProject(ctx, name)
	if errors.Is(err, store.ErrNotFound) {
		return nil, ErrNotManaged
	}
	return p, err
}

// Forget removes the managed definition (files and record) without touching
// running containers.
func (a *Adapter) Forget(ctx context.Context, name string) error {
	if !ValidName(name) {
		return ErrInvalidName
	}
	if err := a.store.DeleteComposeProject(ctx, name); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return ErrNotManaged
		}
		return err
	}
	return os.RemoveAll(a.projectDir(name))
}

// ImportHint tries to read the original compose file of an external project
// from the paths recorded in its labels. This only works when those paths are
// visible to the DockGate process (typically not inside a container).
func (a *Adapter) ImportHint(ctx context.Context, name string) (composeYAML, envFile string, err error) {
	p, err := a.Get(ctx, name)
	if err != nil {
		return "", "", err
	}
	if p.ConfigFiles == "" {
		return "", "", errors.New("project has no config file label")
	}
	var parts []string
	for _, f := range strings.Split(p.ConfigFiles, ",") {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if !filepath.IsAbs(f) && p.WorkingDir != "" {
			f = filepath.Join(p.WorkingDir, f)
		}
		b, err := os.ReadFile(f)
		if err != nil {
			return "", "", fmt.Errorf("cannot read %s from this host: %w", f, err)
		}
		parts = append(parts, string(b))
	}
	if p.WorkingDir != "" {
		if b, err := os.ReadFile(filepath.Join(p.WorkingDir, ".env")); err == nil {
			envFile = string(b)
		}
	}
	return strings.Join(parts, "\n---\n"), envFile, nil
}

// Verb is a deployment operation that requires the stored compose file.
type Verb string

const (
	VerbPull     Verb = "pull"
	VerbUp       Verb = "up"
	VerbRecreate Verb = "recreate"
	VerbDown     Verb = "down"
)

type RunResult struct {
	Verb       Verb     `json:"verb"`
	Command    []string `json:"command"`
	Output     string   `json:"output"`
	Truncated  bool     `json:"truncated"`
	ExitCode   int      `json:"exit_code"`
	DurationMS int64    `json:"duration_ms"`
}

// Run executes one of the fixed deployment commands for a managed project.
func (a *Adapter) Run(ctx context.Context, name string, verb Verb) (*RunResult, error) {
	if _, err := a.Managed(ctx, name); err != nil {
		return nil, err
	}
	var args []string
	timeout := 15 * time.Minute
	switch verb {
	case VerbPull:
		args = []string{"pull"}
	case VerbUp:
		args = []string{"up", "-d", "--remove-orphans"}
	case VerbRecreate:
		args = []string{"up", "-d", "--force-recreate", "--remove-orphans"}
	case VerbDown:
		args = []string{"down"}
		timeout = 5 * time.Minute
	default:
		return nil, fmt.Errorf("unknown compose verb %q", verb)
	}
	start := time.Now()
	out, err := a.runCompose(ctx, name, timeout, args...)
	res := &RunResult{Verb: verb, Command: a.composeArgs(name, args...), DurationMS: time.Since(start).Milliseconds()}
	res.Output, res.Truncated = capOutput(out, 64*1024)
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		res.ExitCode = exitErr.ExitCode()
		return res, fmt.Errorf("docker compose %s exited with %d: %s", verb, res.ExitCode, lastLine(out))
	}
	if err != nil {
		res.ExitCode = -1
		return res, err
	}
	return res, nil
}

func (a *Adapter) composeArgs(name string, args ...string) []string {
	dir := a.projectDir(name)
	base := []string{a.bin, "compose", "--project-name", name, "--project-directory", dir, "--file", filepath.Join(dir, "compose.yaml")}
	return append(base, args...)
}

func (a *Adapter) runCompose(ctx context.Context, name string, timeout time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	full := a.composeArgs(name, args...)
	cmd := exec.CommandContext(ctx, full[0], full[1:]...)
	cmd.Dir = a.projectDir(name)
	cmd.Env = append(os.Environ(), "COMPOSE_ANSI=never", "COMPOSE_PROGRESS=plain")
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	return buf.String(), err
}

func capOutput(s string, max int) (string, bool) {
	if len(s) <= max {
		return s, false
	}
	return s[len(s)-max:], true
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) == 0 {
		return ""
	}
	return strings.TrimSpace(lines[len(lines)-1])
}
