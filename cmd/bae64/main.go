// bae64 is the user-facing CLI. It enrolls itself with bae64-server over
// the tailnet on first run (same flow as bae64d) and then talks to the
// server's HTTP API to chat with the agent, list devices, list fleet
// capabilities.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/chazu/bae64/internal/auth"
	"github.com/chazu/bae64/internal/transport"
	"github.com/chazu/bae64/proto"
)

const Version = "0.1.0-m3"

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "chat":
		runChat(os.Args[2:])
	case "devices":
		runDevices(os.Args[2:])
	case "capabilities", "caps":
		runCapabilities(os.Args[2:])
	case "-h", "--help", "help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand: %s\n", os.Args[1])
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `usage: bae64 <subcommand> [flags]

subcommands:
  chat <message>     send <message> to the agent and stream the response. use "-" to read message from stdin.
  devices            list devices in the fleet
  capabilities       list capabilities published by each device

flags (all subcommands):
  --server=<addr>    server address (default: $BAE64_SERVER, e.g. bae64-server.<tailnet>.ts.net)
  --device-id=<id>   identity to enroll as (default: $BAE64_DEVICE_ID or hostname)
  --tailnet=<name>   tailnet MagicDNS name (default: $BAE64_TAILNET)
`)
}

type cliConfig struct {
	server   string
	deviceID string
	tailnet  string
}

func loadFlags(fs *flag.FlagSet, args []string) cliConfig {
	cfg := cliConfig{
		server:   os.Getenv("BAE64_SERVER"),
		deviceID: os.Getenv("BAE64_DEVICE_ID"),
		tailnet:  os.Getenv("BAE64_TAILNET"),
	}
	fs.StringVar(&cfg.server, "server", cfg.server, "")
	fs.StringVar(&cfg.deviceID, "device-id", cfg.deviceID, "")
	fs.StringVar(&cfg.tailnet, "tailnet", cfg.tailnet, "")
	_ = fs.Parse(args)
	if cfg.deviceID == "" {
		hn, _ := os.Hostname()
		cfg.deviceID = "cli-" + hn
	}
	if cfg.server == "" {
		fmt.Fprintln(os.Stderr, "missing --server (or $BAE64_SERVER)")
		os.Exit(2)
	}
	return cfg
}

func runChat(args []string) {
	fs := flag.NewFlagSet("chat", flag.ExitOnError)
	cfg := loadFlags(fs, args)
	rest := fs.Args()
	if len(rest) == 0 {
		fmt.Fprintln(os.Stderr, "usage: bae64 chat <message>|-")
		os.Exit(2)
	}
	msg := strings.Join(rest, " ")
	if msg == "-" {
		b, err := io.ReadAll(os.Stdin)
		if err != nil {
			fmt.Fprintf(os.Stderr, "read stdin: %v\n", err)
			os.Exit(1)
		}
		msg = strings.TrimSpace(string(b))
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	client, err := newCLIClient(ctx, cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "client: %v\n", err)
		os.Exit(1)
	}
	defer client.close()

	body, _ := json.Marshal(map[string]any{
		"message":       msg,
		"channel":       "cli",
		"channel_user":  cfg.deviceID,
		"origin_device": cfg.deviceID,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"https://"+cfg.server+"/chat", bytes.NewReader(body))
	if err != nil {
		fmt.Fprintf(os.Stderr, "request: %v\n", err)
		os.Exit(1)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")

	resp, err := client.http.Do(req)
	if err != nil {
		fmt.Fprintf(os.Stderr, "chat: %v\n", err)
		os.Exit(1)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(resp.Body)
		fmt.Fprintf(os.Stderr, "chat status %d: %s\n", resp.StatusCode, string(b))
		os.Exit(1)
	}

	streamSSE(resp.Body)
}

func streamSSE(r io.Reader) {
	br := bufio.NewReader(r)
	var (
		event string
		data  bytes.Buffer
	)
	flush := func() {
		if data.Len() == 0 {
			return
		}
		switch event {
		case "text":
			var c struct{ Text string `json:"text"` }
			_ = json.Unmarshal(data.Bytes(), &c)
			if c.Text != "" {
				fmt.Print(c.Text)
			}
		case "tool_use":
			var c struct {
				ToolName  string          `json:"tool_name"`
				ToolInput json.RawMessage `json:"tool_input"`
			}
			_ = json.Unmarshal(data.Bytes(), &c)
			fmt.Fprintf(os.Stderr, "\n[tool: %s %s]\n", c.ToolName, string(c.ToolInput))
		case "tool_result":
			var c struct {
				ToolName   string          `json:"tool_name"`
				ToolResult json.RawMessage `json:"tool_result"`
				Error      string          `json:"error"`
			}
			_ = json.Unmarshal(data.Bytes(), &c)
			if c.Error != "" {
				fmt.Fprintf(os.Stderr, "[tool error: %s] %s\n", c.ToolName, c.Error)
			} else {
				fmt.Fprintf(os.Stderr, "[tool result: %s] %s\n", c.ToolName, string(c.ToolResult))
			}
		case "error":
			var c struct{ Error string `json:"error"` }
			_ = json.Unmarshal(data.Bytes(), &c)
			fmt.Fprintf(os.Stderr, "\n[error] %s\n", c.Error)
		case "done":
			fmt.Println()
		}
		event, data = "", bytes.Buffer{}
	}
	for {
		line, err := br.ReadString('\n')
		if line == "\n" || line == "\r\n" {
			flush()
			continue
		}
		switch {
		case strings.HasPrefix(line, "event: "):
			event = strings.TrimSpace(strings.TrimPrefix(line, "event: "))
		case strings.HasPrefix(line, "data: "):
			data.WriteString(strings.TrimPrefix(line, "data: "))
			data.WriteString(strings.TrimRight(line[6:], "\r\n"))
		case strings.HasPrefix(line, ": "):
			// keepalive
		}
		if err != nil {
			flush()
			return
		}
	}
}

func runDevices(args []string) {
	fs := flag.NewFlagSet("devices", flag.ExitOnError)
	cfg := loadFlags(fs, args)

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	client, err := newCLIClient(ctx, cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "client: %v\n", err)
		os.Exit(1)
	}
	defer client.close()

	resp, err := client.http.Get("https://" + cfg.server + "/devices")
	if err != nil {
		fmt.Fprintf(os.Stderr, "devices: %v\n", err)
		os.Exit(1)
	}
	defer resp.Body.Close()
	var devs []proto.Device
	if err := json.NewDecoder(resp.Body).Decode(&devs); err != nil {
		fmt.Fprintf(os.Stderr, "decode: %v\n", err)
		os.Exit(1)
	}
	for _, d := range devs {
		state := "offline"
		if d.Online {
			state = "online"
		}
		fmt.Printf("%-20s %-8s %s\n", d.ID, state, d.LastHeartbeat.Format(time.RFC3339))
	}
}

func runCapabilities(args []string) {
	fs := flag.NewFlagSet("capabilities", flag.ExitOnError)
	cfg := loadFlags(fs, args)

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	client, err := newCLIClient(ctx, cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "client: %v\n", err)
		os.Exit(1)
	}
	defer client.close()

	resp, err := client.http.Get("https://" + cfg.server + "/capabilities")
	if err != nil {
		fmt.Fprintf(os.Stderr, "capabilities: %v\n", err)
		os.Exit(1)
	}
	defer resp.Body.Close()
	var fleet []proto.DeviceCapabilities
	if err := json.NewDecoder(resp.Body).Decode(&fleet); err != nil {
		fmt.Fprintf(os.Stderr, "decode: %v\n", err)
		os.Exit(1)
	}
	for _, d := range fleet {
		fmt.Printf("=== %s\n", d.DeviceID)
		for _, c := range d.Capabilities {
			fmt.Printf("  %s [%s] — %s\n", c.Name, c.Kind, c.Description)
		}
	}
}

// cliClient bundles a tsnet-backed HTTP client. The CLI joins the tailnet
// just like bae64d so it inherits the WhoIs identity for any biscuit-gated
// endpoint we add to /chat in the future.
type cliClient struct {
	node *transport.Node
	http *http.Client
}

func (c *cliClient) close() {
	if c.node != nil {
		_ = c.node.Close()
	}
}

func newCLIClient(ctx context.Context, cfg cliConfig) (*cliClient, error) {
	stateDir := defaultStateDir()
	node, err := transport.Bringup(ctx, transport.BringupOptions{
		Hostname: cfg.deviceID,
		StateDir: stateDir,
	})
	if err != nil {
		return nil, err
	}
	return &cliClient{node: node, http: node.HTTPClient()}, nil
}

func defaultStateDir() string {
	base, err := os.UserConfigDir()
	if err != nil {
		return ".bae64-cli"
	}
	dir := filepath.Join(base, "bae64-cli")
	_ = os.MkdirAll(dir, 0o700)
	return dir
}

// auth import kept for future biscuit-on-CLI use; currently unused.
var _ = auth.HeaderName
