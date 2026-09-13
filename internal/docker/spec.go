package docker

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
)

// ContainerSpec is the editable subset of a standalone container's
// configuration: enough to create one from the UI and to edit-and-recreate an
// existing one. Everything else Docker reported at inspect time (log driver,
// resource limits, capabilities, …) is carried over unchanged on recreate.
type ContainerSpec struct {
	Name          string              `json:"name"`
	Image         string              `json:"image"`
	Command       []string            `json:"command,omitempty"`
	Entrypoint    []string            `json:"entrypoint,omitempty"`
	Env           []string            `json:"env"`     // KEY=VALUE; values are visible to admins only
	Ports         []PortSpec          `json:"ports"`   // published ports
	Volumes       []string            `json:"volumes"` // "source:target[:ro]" where source is a host path or volume name
	RestartPolicy string              `json:"restart_policy"`
	Network       string              `json:"network,omitempty"`  // network mode: bridge | host | none | <user network>
	Networks      map[string][]string `json:"networks,omitempty"` // additional user networks -> aliases
	Labels        map[string]string   `json:"labels,omitempty"`
	WorkingDir    string              `json:"working_dir,omitempty"`
	User          string              `json:"user,omitempty"`
	Hostname      string              `json:"hostname,omitempty"`
	Privileged    bool                `json:"privileged"`
	ExtraHosts    []string            `json:"extra_hosts,omitempty"`
	CapAdd        []string            `json:"cap_add,omitempty"`
}

type PortSpec struct {
	HostIP        string `json:"host_ip,omitempty"`
	HostPort      int    `json:"host_port"`
	ContainerPort int    `json:"container_port"`
	Protocol      string `json:"protocol"`
}

// String renders the docker-run style form "ip:host:container/proto".
func (p PortSpec) String() string {
	s := strconv.Itoa(p.ContainerPort)
	if p.HostPort > 0 {
		s = strconv.Itoa(p.HostPort) + ":" + s
		if p.HostIP != "" {
			s = p.HostIP + ":" + s
		}
	}
	if p.Protocol != "" && p.Protocol != "tcp" {
		s += "/" + p.Protocol
	}
	return s
}

var nameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)

// ValidName reports whether name is an acceptable Docker container name.
func ValidName(name string) bool { return nameRe.MatchString(name) }

// ParsePortSpec accepts "80", "8080:80", "8080:80/udp" and "127.0.0.1:8080:80".
func ParsePortSpec(s string) (PortSpec, error) {
	s = strings.TrimSpace(s)
	p := PortSpec{Protocol: "tcp"}
	if i := strings.LastIndex(s, "/"); i >= 0 {
		p.Protocol = strings.ToLower(s[i+1:])
		s = s[:i]
		if p.Protocol != "tcp" && p.Protocol != "udp" && p.Protocol != "sctp" {
			return p, fmt.Errorf("bad protocol %q", p.Protocol)
		}
	}
	parts := strings.Split(s, ":")
	var err error
	switch {
	case len(parts) == 1:
		p.ContainerPort, err = atoiPort(parts[0])
	case len(parts) == 2:
		if p.HostPort, err = atoiPort(parts[0]); err == nil {
			p.ContainerPort, err = atoiPort(parts[1])
		}
	default:
		ip := strings.Trim(strings.Join(parts[:len(parts)-2], ":"), "[]")
		if _, e := netip.ParseAddr(ip); e != nil {
			return p, fmt.Errorf("bad host ip %q", ip)
		}
		p.HostIP = ip
		if p.HostPort, err = atoiPort(parts[len(parts)-2]); err == nil {
			p.ContainerPort, err = atoiPort(parts[len(parts)-1])
		}
	}
	if err != nil {
		return p, fmt.Errorf("bad port spec %q: %w", s, err)
	}
	return p, nil
}

func atoiPort(s string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 1 || n > 65535 {
		return 0, fmt.Errorf("port %q out of range", s)
	}
	return n, nil
}

// ValidateVolumeSpec checks "source:target[:ro|rw]" with an absolute target.
func ValidateVolumeSpec(s string) error {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) < 2 || len(parts) > 3 || parts[0] == "" || !strings.HasPrefix(parts[1], "/") {
		return fmt.Errorf("bad volume %q: use host-path-or-volume:/container/path[:ro]", s)
	}
	if len(parts) == 3 && parts[2] != "ro" && parts[2] != "rw" && parts[2] != "z" && parts[2] != "Z" {
		return fmt.Errorf("bad volume option %q in %q", parts[2], s)
	}
	return nil
}

// ParseRestartPolicy accepts "", "no", "always", "unless-stopped", "on-failure[:N]".
func ParseRestartPolicy(s string) (container.RestartPolicy, error) {
	s = strings.TrimSpace(s)
	switch {
	case s == "" || s == "no":
		return container.RestartPolicy{Name: container.RestartPolicyDisabled}, nil
	case s == "always":
		return container.RestartPolicy{Name: container.RestartPolicyAlways}, nil
	case s == "unless-stopped":
		return container.RestartPolicy{Name: container.RestartPolicyUnlessStopped}, nil
	case strings.HasPrefix(s, "on-failure"):
		rp := container.RestartPolicy{Name: container.RestartPolicyOnFailure}
		if _, n, ok := strings.Cut(s, ":"); ok {
			v, err := strconv.Atoi(n)
			if err != nil || v < 0 {
				return rp, fmt.Errorf("bad retry count in %q", s)
			}
			rp.MaximumRetryCount = v
		}
		return rp, nil
	}
	return container.RestartPolicy{}, fmt.Errorf("unknown restart policy %q", s)
}

func (s *ContainerSpec) validate() error {
	if !ValidName(s.Name) {
		return fmt.Errorf("invalid container name %q", s.Name)
	}
	if strings.TrimSpace(s.Image) == "" {
		return errors.New("image is required")
	}
	for _, v := range s.Volumes {
		if err := ValidateVolumeSpec(v); err != nil {
			return err
		}
	}
	for _, e := range s.Env {
		if !strings.Contains(e, "=") {
			return fmt.Errorf("bad env entry %q: use KEY=VALUE", e)
		}
	}
	if _, err := ParseRestartPolicy(s.RestartPolicy); err != nil {
		return err
	}
	return nil
}

// applySpec writes the editable fields onto Docker's config structs. On a
// fresh create the structs are empty; on recreate they come from inspect.
func applySpec(cfg *container.Config, host *container.HostConfig, netcfg *network.NetworkingConfig, s ContainerSpec) error {
	cfg.Image = strings.TrimSpace(s.Image)
	cfg.Cmd = s.Command
	cfg.Entrypoint = s.Entrypoint
	cfg.Env = s.Env
	cfg.Labels = s.Labels
	cfg.WorkingDir = s.WorkingDir
	cfg.User = s.User
	cfg.Hostname = s.Hostname
	cfg.ExposedPorts = network.PortSet{}
	host.PortBindings = network.PortMap{}
	for _, p := range s.Ports {
		proto := p.Protocol
		if proto == "" {
			proto = "tcp"
		}
		port, ok := network.PortFrom(uint16(p.ContainerPort), network.IPProtocol(proto))
		if !ok {
			return fmt.Errorf("bad port %d/%s", p.ContainerPort, proto)
		}
		cfg.ExposedPorts[port] = struct{}{}
		if p.HostPort > 0 {
			b := network.PortBinding{HostPort: strconv.Itoa(p.HostPort)}
			if p.HostIP != "" {
				addr, err := netip.ParseAddr(p.HostIP)
				if err != nil {
					return fmt.Errorf("bad host ip %q", p.HostIP)
				}
				b.HostIP = addr
			}
			host.PortBindings[port] = append(host.PortBindings[port], b)
		}
	}
	host.Binds = s.Volumes
	host.Mounts = nil // volumes are expressed as binds after editing
	rp, err := ParseRestartPolicy(s.RestartPolicy)
	if err != nil {
		return err
	}
	host.RestartPolicy = rp
	if s.Network != "" {
		host.NetworkMode = container.NetworkMode(s.Network)
	}
	host.Privileged = s.Privileged
	host.ExtraHosts = s.ExtraHosts
	host.CapAdd = s.CapAdd
	netcfg.EndpointsConfig = map[string]*network.EndpointSettings{}
	for name, aliases := range s.Networks {
		if isBuiltinNetwork(name) {
			continue
		}
		netcfg.EndpointsConfig[name] = &network.EndpointSettings{Aliases: aliases}
	}
	return nil
}

func isBuiltinNetwork(name string) bool {
	return name == "bridge" || name == "host" || name == "none" || name == "default"
}

// SpecFromInspect derives the editable subset from a live container. imageEnv
// and friends (the old image's defaults) are subtracted so that a later
// recreate with a newer image picks up the image's new defaults instead of
// pinning the old ones.
func SpecFromInspect(ci container.InspectResponse, img *container.Config) ContainerSpec {
	sp := ContainerSpec{Name: strings.TrimPrefix(ci.Name, "/"), Env: []string{}, Ports: []PortSpec{}, Volumes: []string{}, RestartPolicy: "no"}
	idPrefix := ci.ID
	if len(idPrefix) > 12 {
		idPrefix = idPrefix[:12]
	}
	if cfg := ci.Config; cfg != nil {
		sp.Image = cfg.Image
		sp.Command = cfg.Cmd
		sp.Entrypoint = cfg.Entrypoint
		sp.Env = cfg.Env
		sp.Labels = cfg.Labels
		sp.WorkingDir = cfg.WorkingDir
		sp.User = cfg.User
		if cfg.Hostname != "" && cfg.Hostname != idPrefix {
			sp.Hostname = cfg.Hostname
		}
		if img != nil {
			sp.Env = subtract(cfg.Env, img.Env)
			sp.Labels = subtractMap(cfg.Labels, img.Labels)
			if equalSlices(cfg.Cmd, img.Cmd) {
				sp.Command = nil
			}
			if equalSlices(cfg.Entrypoint, img.Entrypoint) {
				sp.Entrypoint = nil
			}
			if cfg.WorkingDir == img.WorkingDir {
				sp.WorkingDir = ""
			}
			if cfg.User == img.User {
				sp.User = ""
			}
		}
	}
	covered := map[string]bool{}
	if hc := ci.HostConfig; hc != nil {
		for _, b := range hc.Binds {
			sp.Volumes = append(sp.Volumes, b)
			if parts := strings.Split(b, ":"); len(parts) >= 2 {
				covered[parts[1]] = true
			}
		}
		for _, m := range hc.Mounts {
			if m.Type == mount.TypeBind || m.Type == mount.TypeVolume {
				v := m.Source + ":" + m.Target
				if m.ReadOnly {
					v += ":ro"
				}
				sp.Volumes = append(sp.Volumes, v)
				covered[m.Target] = true
			}
		}
		sp.RestartPolicy = string(hc.RestartPolicy.Name)
		if sp.RestartPolicy == "" {
			sp.RestartPolicy = "no"
		}
		if hc.RestartPolicy.IsOnFailure() && hc.RestartPolicy.MaximumRetryCount > 0 {
			sp.RestartPolicy += ":" + strconv.Itoa(hc.RestartPolicy.MaximumRetryCount)
		}
		sp.Network = string(hc.NetworkMode)
		if sp.Network == "default" {
			sp.Network = ""
		}
		sp.Privileged = hc.Privileged
		sp.ExtraHosts = hc.ExtraHosts
		sp.CapAdd = hc.CapAdd
		for port, bindings := range hc.PortBindings {
			for _, b := range bindings {
				ps := PortSpec{ContainerPort: int(port.Num()), Protocol: string(port.Proto())}
				ps.HostPort, _ = strconv.Atoi(b.HostPort)
				if b.HostIP.IsValid() && !b.HostIP.IsUnspecified() {
					ps.HostIP = b.HostIP.String()
				}
				sp.Ports = append(sp.Ports, ps)
			}
		}
	}
	// anonymous volumes become explicit named-volume binds so data survives a recreate
	for _, m := range ci.Mounts {
		if m.Type == mount.TypeVolume && m.Name != "" && !covered[m.Destination] {
			v := m.Name + ":" + m.Destination
			if !m.RW {
				v += ":ro"
			}
			sp.Volumes = append(sp.Volumes, v)
		}
	}
	if ci.NetworkSettings != nil {
		for name, ep := range ci.NetworkSettings.Networks {
			if isBuiltinNetwork(name) || name == sp.Network {
				continue
			}
			if sp.Networks == nil {
				sp.Networks = map[string][]string{}
			}
			var aliases []string
			for _, a := range ep.Aliases {
				if a != idPrefix {
					aliases = append(aliases, a)
				}
			}
			sp.Networks[name] = aliases
		}
	}
	sort.Slice(sp.Ports, func(i, j int) bool { return sp.Ports[i].ContainerPort < sp.Ports[j].ContainerPort })
	return sp
}

func subtract(a, b []string) []string {
	drop := map[string]bool{}
	for _, x := range b {
		drop[x] = true
	}
	out := []string{}
	for _, x := range a {
		if !drop[x] {
			out = append(out, x)
		}
	}
	return out
}

func subtractMap(a, b map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range a {
		if bv, ok := b[k]; !ok || bv != v {
			out[k] = v
		}
	}
	return out
}

func equalSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// imageConfig returns the image's default config, or nil if unavailable.
func (c *Client) imageConfig(ctx context.Context, ref string) *container.Config {
	res, err := c.cli.ImageInspect(ctx, ref)
	if err != nil || res.Config == nil {
		return nil
	}
	ic := res.Config
	return &container.Config{Env: ic.Env, Labels: ic.Labels, Cmd: ic.Cmd, Entrypoint: ic.Entrypoint, WorkingDir: ic.WorkingDir, User: ic.User}
}

// ContainerSpec returns the editable configuration of an existing container.
func (c *Client) ContainerSpec(ctx context.Context, id string) (*ContainerSpec, error) {
	res, err := c.cli.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil {
		return nil, wrap(err)
	}
	sp := SpecFromInspect(res.Container, c.imageConfig(ctx, res.Container.Image))
	return &sp, nil
}

// ensureImage pulls the image when pull is requested or it is missing locally.
func (c *Client) ensureImage(ctx context.Context, ref string, pull bool) (pulled bool, status string, err error) {
	if !pull {
		if _, err := c.cli.ImageInspect(ctx, ref); err == nil {
			return false, "", nil
		}
	}
	res, err := c.PullImage(ctx, ref)
	if err != nil {
		return false, "", fmt.Errorf("pull %s: %w", ref, err)
	}
	return true, res.Status, nil
}

type CreateResult struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Pulled   bool     `json:"pulled"`
	Warnings []string `json:"warnings,omitempty"`
}

// CreateContainer creates and starts a standalone container from a spec.
func (c *Client) CreateContainer(ctx context.Context, spec ContainerSpec, pull bool) (*CreateResult, error) {
	if err := spec.validate(); err != nil {
		return nil, err
	}
	cfg, host, netcfg := &container.Config{}, &container.HostConfig{}, &network.NetworkingConfig{}
	if err := applySpec(cfg, host, netcfg, spec); err != nil {
		return nil, err
	}
	pulled, _, err := c.ensureImage(ctx, cfg.Image, pull)
	if err != nil {
		return nil, err
	}
	created, err := c.cli.ContainerCreate(ctx, client.ContainerCreateOptions{Config: cfg, HostConfig: host, NetworkingConfig: netcfg, Name: spec.Name})
	if err != nil {
		return nil, wrap(err)
	}
	if err := c.StartContainer(ctx, created.ID); err != nil {
		return &CreateResult{ID: created.ID, Name: spec.Name, Pulled: pulled, Warnings: created.Warnings}, fmt.Errorf("created but failed to start: %w", err)
	}
	return &CreateResult{ID: created.ID, Name: spec.Name, Pulled: pulled, Warnings: created.Warnings}, nil
}

type RecreateOptions struct {
	Pull bool           // pull the image before recreating
	Spec *ContainerSpec // nil = keep the current configuration
}

type RecreateResult struct {
	OldID      string   `json:"old_id"`
	NewID      string   `json:"new_id"`
	Name       string   `json:"name"`
	Pulled     bool     `json:"pulled"`
	PullStatus string   `json:"pull_status,omitempty"`
	Warnings   []string `json:"warnings,omitempty"`
}

// RecreateContainer replaces a container with a new one of the same name,
// keeping its full configuration (or applying an edited spec), the way
// `docker compose up --force-recreate` does for a service: rename the old
// container aside, create the new one, swap them, then remove the old one.
// Named and anonymous volumes are preserved; host-side data is never deleted.
func (c *Client) RecreateContainer(ctx context.Context, id string, o RecreateOptions) (*RecreateResult, error) {
	res, err := c.cli.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil {
		return nil, wrap(err)
	}
	ci := res.Container
	name := strings.TrimPrefix(ci.Name, "/")
	cfg, host := ci.Config, ci.HostConfig
	if cfg == nil {
		cfg = &container.Config{}
	}
	if host == nil {
		host = &container.HostConfig{}
	}
	netcfg := &network.NetworkingConfig{EndpointsConfig: map[string]*network.EndpointSettings{}}
	if ci.NetworkSettings != nil {
		for n, ep := range ci.NetworkSettings.Networks {
			if isBuiltinNetwork(n) || ep == nil {
				continue
			}
			netcfg.EndpointsConfig[n] = &network.EndpointSettings{Aliases: ep.Aliases, IPAMConfig: ep.IPAMConfig, Links: ep.Links, DriverOpts: ep.DriverOpts}
		}
	}
	// Strip values that merely echo the old image's defaults so the new image's
	// defaults apply, and drop the auto-generated hostname (= old id prefix).
	if img := c.imageConfig(ctx, ci.Image); img != nil {
		cfg.Env = subtract(cfg.Env, img.Env)
		cfg.Labels = subtractMap(cfg.Labels, img.Labels)
		if equalSlices(cfg.Cmd, img.Cmd) {
			cfg.Cmd = nil
		}
		if equalSlices(cfg.Entrypoint, img.Entrypoint) {
			cfg.Entrypoint = nil
		}
		if cfg.WorkingDir == img.WorkingDir {
			cfg.WorkingDir = ""
		}
		if cfg.User == img.User {
			cfg.User = ""
		}
	}
	if cfg.Hostname != "" && strings.HasPrefix(ci.ID, cfg.Hostname) {
		cfg.Hostname = ""
	}
	// Keep anonymous volumes by turning them into explicit binds.
	covered := map[string]bool{}
	for _, b := range host.Binds {
		if parts := strings.Split(b, ":"); len(parts) >= 2 {
			covered[parts[1]] = true
		}
	}
	for _, m := range host.Mounts {
		covered[m.Target] = true
	}
	for _, m := range ci.Mounts {
		if m.Type == mount.TypeVolume && m.Name != "" && !covered[m.Destination] {
			v := m.Name + ":" + m.Destination
			if !m.RW {
				v += ":ro"
			}
			host.Binds = append(host.Binds, v)
		}
	}
	if o.Spec != nil {
		if o.Spec.Name == "" {
			o.Spec.Name = name
		}
		if err := o.Spec.validate(); err != nil {
			return nil, err
		}
		if err := applySpec(cfg, host, netcfg, *o.Spec); err != nil {
			return nil, err
		}
		name = o.Spec.Name
	}
	pulled, pullStatus, err := c.ensureImage(ctx, cfg.Image, o.Pull)
	if err != nil {
		return nil, err
	}

	tmpName := name + "-old-" + randomHex(3)
	if _, err := c.cli.ContainerRename(ctx, ci.ID, client.ContainerRenameOptions{NewName: tmpName}); err != nil {
		return nil, fmt.Errorf("rename old container: %w", wrap(err))
	}
	oldName := strings.TrimPrefix(ci.Name, "/")
	restoreOld := func() { _, _ = c.cli.ContainerRename(ctx, ci.ID, client.ContainerRenameOptions{NewName: oldName}) }

	created, err := c.cli.ContainerCreate(ctx, client.ContainerCreateOptions{Config: cfg, HostConfig: host, NetworkingConfig: netcfg, Name: name})
	if err != nil {
		restoreOld()
		return nil, fmt.Errorf("create new container: %w", wrap(err))
	}
	wasRunning := ci.State != nil && ci.State.Running
	if wasRunning {
		if err := c.StopContainer(ctx, ci.ID, 10); err != nil {
			_ = c.RemoveContainer(ctx, created.ID, true, false)
			restoreOld()
			return nil, fmt.Errorf("stop old container: %w", err)
		}
	}
	if err := c.StartContainer(ctx, created.ID); err != nil {
		_ = c.RemoveContainer(ctx, created.ID, true, false)
		restoreOld()
		if wasRunning {
			_ = c.StartContainer(ctx, ci.ID)
		}
		return nil, fmt.Errorf("start new container: %w", err)
	}
	if err := c.RemoveContainer(ctx, ci.ID, true, false); err != nil {
		return &RecreateResult{OldID: ci.ID, NewID: created.ID, Name: name, Pulled: pulled, PullStatus: pullStatus, Warnings: append(created.Warnings, "old container "+tmpName+" could not be removed: "+err.Error())}, nil
	}
	return &RecreateResult{OldID: ci.ID, NewID: created.ID, Name: name, Pulled: pulled, PullStatus: pullStatus, Warnings: created.Warnings}, nil
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
