package docker

import (
	"net/netip"
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"
)

func TestParsePortSpec(t *testing.T) {
	cases := map[string]PortSpec{
		"80":                {ContainerPort: 80, Protocol: "tcp"},
		"8080:80":           {HostPort: 8080, ContainerPort: 80, Protocol: "tcp"},
		"8080:80/udp":       {HostPort: 8080, ContainerPort: 80, Protocol: "udp"},
		"127.0.0.1:8080:80": {HostIP: "127.0.0.1", HostPort: 8080, ContainerPort: 80, Protocol: "tcp"},
		"[::1]:8080:80/tcp": {HostIP: "::1", HostPort: 8080, ContainerPort: 80, Protocol: "tcp"},
		" 443:8443 ":        {HostPort: 443, ContainerPort: 8443, Protocol: "tcp"},
	}
	for in, want := range cases {
		got, err := ParsePortSpec(in)
		if err != nil || got != want {
			t.Errorf("%q: got %+v (%v), want %+v", in, got, err, want)
		}
		if got.String() == "" {
			t.Errorf("%q: empty String()", in)
		}
	}
	for _, bad := range []string{"", "abc", "0:80", "80/icmp", "1.2.3:80:80", "70000"} {
		if _, err := ParsePortSpec(bad); err == nil {
			t.Errorf("%q should fail", bad)
		}
	}
}

func TestValidateVolumeAndRestart(t *testing.T) {
	for _, ok := range []string{"/data:/app/data", "myvol:/var/lib/x:ro", "/a:/b:rw"} {
		if err := ValidateVolumeSpec(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "/only", "vol:relative", ":/x", "/a:/b:zz"} {
		if err := ValidateVolumeSpec(bad); err == nil {
			t.Errorf("%q should fail", bad)
		}
	}
	rp, err := ParseRestartPolicy("on-failure:3")
	if err != nil || !rp.IsOnFailure() || rp.MaximumRetryCount != 3 {
		t.Fatalf("on-failure:3 -> %+v %v", rp, err)
	}
	if _, err := ParseRestartPolicy("sometimes"); err == nil {
		t.Fatal("bad policy accepted")
	}
}

func TestSpecFromInspect(t *testing.T) {
	id := "abcdef123456" + "7890abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234"
	port, _ := network.PortFrom(80, "tcp")
	ci := container.InspectResponse{
		ID:   id,
		Name: "/web",
		Config: &container.Config{
			Image: "nginx:1.25", Hostname: "abcdef123456",
			Env:    []string{"PATH=/usr/bin", "NGINX_VERSION=1.25", "APP_MODE=prod"},
			Cmd:    []string{"nginx", "-g", "daemon off;"},
			Labels: map[string]string{"maintainer": "nginx", "team": "ops"},
		},
		HostConfig: &container.HostConfig{
			Binds:         []string{"/srv/web:/usr/share/nginx/html:ro"},
			PortBindings:  network.PortMap{port: {{HostIP: netip.MustParseAddr("0.0.0.0"), HostPort: "8080"}}},
			RestartPolicy: container.RestartPolicy{Name: container.RestartPolicyUnlessStopped},
			NetworkMode:   "bridge",
		},
		Mounts: []container.MountPoint{
			{Type: mount.TypeBind, Source: "/srv/web", Destination: "/usr/share/nginx/html", RW: false},
			{Type: mount.TypeVolume, Name: "3f9a", Destination: "/var/cache/nginx", RW: true}, // anonymous
		},
		NetworkSettings: &container.NetworkSettings{Networks: map[string]*network.EndpointSettings{
			"bridge":  {},
			"backend": {Aliases: []string{"web", "abcdef123456"}},
		}},
	}
	img := &container.Config{Env: []string{"PATH=/usr/bin", "NGINX_VERSION=1.25"}, Cmd: []string{"nginx", "-g", "daemon off;"}, Labels: map[string]string{"maintainer": "nginx"}}
	sp := SpecFromInspect(ci, img)
	if sp.Name != "web" || sp.Image != "nginx:1.25" || sp.Hostname != "" {
		t.Fatalf("basic fields: %+v", sp)
	}
	if len(sp.Env) != 1 || sp.Env[0] != "APP_MODE=prod" {
		t.Fatalf("image env should be subtracted: %v", sp.Env)
	}
	if sp.Command != nil {
		t.Fatalf("image cmd should be dropped: %v", sp.Command)
	}
	if len(sp.Labels) != 1 || sp.Labels["team"] != "ops" {
		t.Fatalf("labels: %v", sp.Labels)
	}
	if len(sp.Volumes) != 2 || sp.Volumes[0] != "/srv/web:/usr/share/nginx/html:ro" || sp.Volumes[1] != "3f9a:/var/cache/nginx" {
		t.Fatalf("volumes (anonymous volume must become a named bind): %v", sp.Volumes)
	}
	if len(sp.Ports) != 1 || sp.Ports[0].HostPort != 8080 || sp.Ports[0].ContainerPort != 80 || sp.Ports[0].HostIP != "" {
		t.Fatalf("ports: %+v", sp.Ports)
	}
	if sp.RestartPolicy != "unless-stopped" || sp.Network != "bridge" {
		t.Fatalf("restart/network: %s %s", sp.RestartPolicy, sp.Network)
	}
	if al := sp.Networks["backend"]; len(al) != 1 || al[0] != "web" {
		t.Fatalf("network aliases should drop the id prefix: %v", sp.Networks)
	}
	if _, ok := sp.Networks["bridge"]; ok {
		t.Fatal("builtin network must not appear in Networks")
	}
	// round trip into docker structs
	cfg, host, netcfg := &container.Config{}, &container.HostConfig{}, &network.NetworkingConfig{}
	if err := applySpec(cfg, host, netcfg, sp); err != nil {
		t.Fatal(err)
	}
	if len(host.PortBindings[port]) != 1 || host.PortBindings[port][0].HostPort != "8080" || len(host.Binds) != 2 || netcfg.EndpointsConfig["backend"] == nil {
		t.Fatalf("applySpec: %+v %+v", host, netcfg)
	}
}
