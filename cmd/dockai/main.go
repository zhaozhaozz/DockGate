// Command dockai is the small helper used in "Skill + API" mode. It keeps the
// agent credential out of the Markdown skill, redeems invites and calls the
// DockGate REST API. Output is JSON (or raw text for logs) so an agent can
// read it directly.
//
//	dockai claim <invite-url> [--name "Claude Code / MacBook"] [--type claude-code]
//	dockai connect --server URL --credential dg_ak_...
//	dockai whoami | resources | grants
//	dockai container get|logs|stats|start|stop|restart|remove <container>
//	dockai container exec <container> -- <cmd> [args...]
//	dockai compose get|logs|start|stop|restart|pull|up|recreate|down <project>
//	dockai image get|pull|remove <ref>
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type credentials struct {
	Default string            `json:"default"`
	Servers map[string]string `json:"servers"` // base url -> credential
}

func credPath() string {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "dockai", "credentials.json")
}

func loadCreds() *credentials {
	c := &credentials{Servers: map[string]string{}}
	if b, err := os.ReadFile(credPath()); err == nil {
		_ = json.Unmarshal(b, c)
	}
	if c.Servers == nil {
		c.Servers = map[string]string{}
	}
	return c
}

func saveCreds(c *credentials) error {
	p := credPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	return os.WriteFile(p, b, 0o600)
}

type client struct {
	base string
	cred string
	http *http.Client
}

func (c *client) do(method, path string, body any, out any) error {
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, strings.TrimRight(c.base, "/")+path, rdr)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.cred != "" {
		req.Header.Set("Authorization", "Bearer "+c.cred)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	if res.StatusCode >= 400 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(data, &e)
		if e.Error == "" {
			e.Error = strings.TrimSpace(string(data))
		}
		return fmt.Errorf("%s (HTTP %d)", e.Error, res.StatusCode)
	}
	switch o := out.(type) {
	case nil:
		return nil
	case *string:
		*o = string(data)
		return nil
	default:
		return json.Unmarshal(data, out)
	}
}

func printJSON(v any) {
	b, _ := json.MarshalIndent(v, "", "  ")
	fmt.Println(string(b))
}

func die(err error) {
	fmt.Fprintln(os.Stderr, "dockai:", err)
	os.Exit(1)
}

func usage() {
	fmt.Fprint(os.Stderr, `dockai - DockGate helper for AI agents

  dockai claim <invite-url> [--name NAME] [--type TYPE]
  dockai connect --server URL --credential dg_ak_...
  dockai whoami | resources | grants
  dockai container get|logs|stats|start|stop|restart|remove <container>
  dockai container recreate <container> [--pull]
  dockai container exec <container> [--timeout 30] -- <cmd> [args...]
  dockai compose get|logs|start|stop|restart|pull|up|recreate|down <project>
  dockai image get|pull|remove <ref>

Global flags: --server URL (or DOCKAI_SERVER). Credentials: `+credPath()+`
`)
	os.Exit(2)
}

func main() {
	args := os.Args[1:]
	server := os.Getenv("DOCKAI_SERVER")
	// pull a global --server out of anywhere in the arg list
	var rest []string
	for i := 0; i < len(args); i++ {
		if args[i] == "--server" && i+1 < len(args) {
			server = args[i+1]
			i++
			continue
		}
		rest = append(rest, args[i])
	}
	if len(rest) == 0 {
		usage()
	}
	creds := loadCreds()
	cmd, rest := rest[0], rest[1:]

	switch cmd {
	case "connect":
		fs := flag.NewFlagSet("connect", flag.ExitOnError)
		srv := fs.String("server", server, "DockGate base URL")
		cred := fs.String("credential", "", "agent credential (dg_ak_...)")
		_ = fs.Parse(rest)
		if *srv == "" || *cred == "" {
			die(errors.New("--server and --credential are required"))
		}
		c := &client{base: *srv, cred: *cred, http: &http.Client{Timeout: 30 * time.Second}}
		var me map[string]any
		if err := c.do("GET", "/api/agent/me", nil, &me); err != nil {
			die(err)
		}
		creds.Servers[*srv] = *cred
		creds.Default = *srv
		if err := saveCreds(creds); err != nil {
			die(err)
		}
		printJSON(map[string]any{"connected": *srv, "agent": me})
		return
	case "claim":
		fs := flag.NewFlagSet("claim", flag.ExitOnError)
		name := fs.String("name", "", "agent name used when this invite registers a new agent")
		typ := fs.String("type", "", "agent type, e.g. claude-code")
		var invite string
		if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
			invite, rest = rest[0], rest[1:]
		}
		_ = fs.Parse(rest)
		if invite == "" && fs.NArg() > 0 {
			invite = fs.Arg(0)
		}
		if invite == "" {
			die(errors.New("invite url or code is required"))
		}
		if server == "" {
			if u, err := url.Parse(invite); err == nil && u.Scheme != "" {
				server = u.Scheme + "://" + u.Host
			} else {
				server = creds.Default
			}
		}
		if server == "" {
			die(errors.New("cannot determine server; pass the full invite URL or --server"))
		}
		c := &client{base: server, cred: creds.Servers[server], http: &http.Client{Timeout: 30 * time.Second}}
		if c.cred == "" && *name == "" {
			host, _ := os.Hostname()
			*name = "Agent / " + host
		}
		var res struct {
			Grant      map[string]any `json:"grant"`
			Agent      map[string]any `json:"agent"`
			Credential string         `json:"credential"`
			Message    string         `json:"message"`
		}
		if err := c.do("POST", "/api/agent/invites/claim", map[string]any{"invite": invite, "agent_name": *name, "agent_type": *typ}, &res); err != nil {
			die(err)
		}
		if res.Credential != "" {
			creds.Servers[server] = res.Credential
			creds.Default = server
			if err := saveCreds(creds); err != nil {
				die(err)
			}
			res.Credential = "(saved to " + credPath() + ")"
		}
		printJSON(res)
		return
	}

	if server == "" {
		server = creds.Default
	}
	if server == "" {
		die(errors.New("no server configured; run `dockai claim <invite-url>` or `dockai connect` first"))
	}
	cred := creds.Servers[server]
	if cred == "" {
		die(fmt.Errorf("no credential stored for %s", server))
	}
	c := &client{base: server, cred: cred, http: &http.Client{Timeout: 20 * time.Minute}}

	var out any
	var err error
	switch cmd {
	case "whoami":
		err = c.do("GET", "/api/agent/me", nil, &out)
	case "resources":
		err = c.do("GET", "/api/agent/resources", nil, &out)
	case "grants":
		err = c.do("GET", "/api/agent/grants", nil, &out)
	case "container":
		out, err = containerCmd(c, rest)
	case "compose":
		out, err = composeCmd(c, rest)
	case "image":
		out, err = imageCmd(c, rest)
	default:
		usage()
	}
	if err != nil {
		die(err)
	}
	if s, ok := out.(string); ok {
		fmt.Print(s)
		return
	}
	printJSON(out)
}

func containerCmd(c *client, args []string) (any, error) {
	if len(args) < 2 {
		usage()
	}
	verb, id := args[0], args[1]
	p := "/api/agent/containers/" + url.PathEscape(id)
	var out any
	switch verb {
	case "get":
		return out, c.do("GET", p, nil, &out)
	case "logs":
		fs := flag.NewFlagSet("logs", flag.ExitOnError)
		tail := fs.Int("tail", 100, "trailing lines")
		since := fs.String("since", "", "only newer than, e.g. 10m")
		ts := fs.Bool("timestamps", false, "show timestamps")
		_ = fs.Parse(args[2:])
		var text string
		return text, c.do("GET", fmt.Sprintf("%s/logs?tail=%d&since=%s&timestamps=%v", p, *tail, *since, *ts), nil, &text)
	case "stats":
		return out, c.do("GET", p+"/stats", nil, &out)
	case "start", "stop", "restart":
		return out, c.do("POST", p+"/"+verb, map[string]any{}, &out)
	case "recreate":
		fs := flag.NewFlagSet("recreate", flag.ExitOnError)
		pull := fs.Bool("pull", false, "pull the latest image first")
		_ = fs.Parse(args[2:])
		return out, c.do("POST", p+"/recreate", map[string]any{"pull": *pull}, &out)
	case "remove":
		fs := flag.NewFlagSet("remove", flag.ExitOnError)
		force := fs.Bool("force", false, "force remove")
		_ = fs.Parse(args[2:])
		return out, c.do("DELETE", fmt.Sprintf("%s?force=%v", p, *force), nil, &out)
	case "exec":
		fs := flag.NewFlagSet("exec", flag.ExitOnError)
		timeout := fs.Int("timeout", 30, "seconds")
		workdir := fs.String("workdir", "", "working directory")
		var cmd []string
		rest := args[2:]
		for i, a := range rest {
			if a == "--" {
				cmd = rest[i+1:]
				rest = rest[:i]
				break
			}
		}
		_ = fs.Parse(rest)
		if len(cmd) == 0 {
			cmd = fs.Args()
		}
		if len(cmd) == 0 {
			return nil, errors.New("exec needs a command after --")
		}
		return out, c.do("POST", p+"/exec", map[string]any{"cmd": cmd, "timeout_seconds": *timeout, "working_dir": *workdir}, &out)
	}
	usage()
	return nil, nil
}

func composeCmd(c *client, args []string) (any, error) {
	if len(args) < 2 {
		usage()
	}
	verb, name := args[0], args[1]
	p := "/api/agent/compose/" + url.PathEscape(name)
	var out any
	switch verb {
	case "get":
		return out, c.do("GET", p, nil, &out)
	case "logs":
		fs := flag.NewFlagSet("logs", flag.ExitOnError)
		tail := fs.Int("tail", 100, "trailing lines per service")
		since := fs.String("since", "", "only newer than, e.g. 10m")
		_ = fs.Parse(args[2:])
		var text string
		return text, c.do("GET", fmt.Sprintf("%s/logs?tail=%d&since=%s", p, *tail, *since), nil, &text)
	case "start", "stop", "restart", "pull", "up", "recreate", "down":
		return out, c.do("POST", p+"/"+verb, map[string]any{}, &out)
	}
	usage()
	return nil, nil
}

func imageCmd(c *client, args []string) (any, error) {
	if len(args) < 2 {
		usage()
	}
	verb, ref := args[0], args[1]
	var out any
	switch verb {
	case "get":
		return out, c.do("GET", "/api/agent/images/inspect?ref="+url.QueryEscape(ref), nil, &out)
	case "pull":
		return out, c.do("POST", "/api/agent/images/pull", map[string]any{"ref": ref}, &out)
	case "remove":
		return out, c.do("POST", "/api/agent/images/remove", map[string]any{"ref": ref}, &out)
	}
	usage()
	return nil, nil
}
