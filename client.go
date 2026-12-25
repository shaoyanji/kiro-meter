package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// ErrAuth marks a 401/403 from the gateway.
var ErrAuth = errors.New("authentication failed")

// ErrNoToken is returned when no token can be resolved.
var ErrNoToken = errors.New("no token: set the environment variable named by --token-env or use --token-file")

// ResolveToken reads the token from the env var named envName, or from file
// when file is non-empty. The token is never accepted on the command line.
func ResolveToken(envName, file string, getenv func(string) string, readFile func(string) ([]byte, error)) (string, error) {
	if file != "" {
		b, err := readFile(file)
		if err != nil {
			return "", fmt.Errorf("read token file: %w", err)
		}
		if t := strings.TrimSpace(string(b)); t != "" {
			return t, nil
		}
		return "", ErrNoToken
	}
	if envName != "" {
		if t := strings.TrimSpace(getenv(envName)); t != "" {
			return t, nil
		}
	}
	return "", ErrNoToken
}

func osReadFile(p string) ([]byte, error) { return os.ReadFile(p) }

// Health is the subset of /healthz kiro-meter uses.
type Health struct {
	Service string `json:"service"`
	Status  string `json:"status"`
	Version string `json:"version"`
}

// Client talks to a kiro-mcp gateway read-only.
type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

// NewClient builds a client with a request timeout.
func NewClient(base, token string) *Client {
	return &Client{BaseURL: strings.TrimRight(base, "/"), Token: token, HTTP: &http.Client{Timeout: 30 * time.Second}}
}

func (c *Client) do(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return nil, ErrAuth
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("gateway returned HTTP %d", resp.StatusCode)
	}
	return data, nil
}

// Healthz calls GET /healthz.
func (c *Client) Healthz(ctx context.Context) (Health, error) {
	var h Health
	data, err := c.do(ctx, http.MethodGet, "/healthz", nil)
	if err != nil {
		return h, err
	}
	if err := json.Unmarshal(data, &h); err != nil {
		return h, fmt.Errorf("decode healthz: %w", err)
	}
	return h, nil
}

type rpcResponse struct {
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// callTool performs JSON-RPC tools/call and returns the tool payload. The
// payload is taken from result.structuredContent, from result.content[].text
// parsed as JSON, or from result itself when it already is the payload.
func (c *Client) callTool(ctx context.Context, name string, args map[string]any) (json.RawMessage, error) {
	req, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": name, "arguments": args},
	})
	data, err := c.do(ctx, http.MethodPost, "/", req)
	if err != nil {
		return nil, err
	}
	return ExtractToolPayload(data)
}

// ExtractToolPayload unwraps a JSON-RPC tools/call response body.
func ExtractToolPayload(data []byte) (json.RawMessage, error) {
	var r rpcResponse
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("decode rpc response: %w", err)
	}
	if r.Error != nil {
		return nil, fmt.Errorf("rpc error %d: %s", r.Error.Code, r.Error.Message)
	}
	if len(r.Result) == 0 {
		return nil, errors.New("rpc response has no result")
	}
	var res struct {
		StructuredContent json.RawMessage `json:"structuredContent"`
		Content           []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(r.Result, &res); err != nil {
		return nil, fmt.Errorf("decode rpc result: %w", err)
	}
	if res.IsError {
		msg := "tool error"
		if len(res.Content) > 0 {
			msg = res.Content[0].Text
		}
		return nil, errors.New(msg)
	}
	if len(res.StructuredContent) > 0 && string(res.StructuredContent) != "null" {
		return res.StructuredContent, nil
	}
	for _, c := range res.Content {
		if c.Type == "text" || c.Type == "" {
			if json.Valid([]byte(c.Text)) {
				return json.RawMessage(c.Text), nil
			}
		}
	}
	return r.Result, nil
}

// ListJobs calls kiro_list.
func (c *Client) ListJobs(ctx context.Context, limit int, status string) ([]Job, error) {
	args := map[string]any{"limit": limit}
	if status != "" {
		args["status"] = status
	}
	p, err := c.callTool(ctx, "kiro_list", args)
	if err != nil {
		return nil, err
	}
	var out struct {
		Jobs []Job `json:"jobs"`
	}
	if err := json.Unmarshal(p, &out); err != nil {
		return nil, fmt.Errorf("decode kiro_list: %w", err)
	}
	return out.Jobs, nil
}

// Result calls kiro_result and returns the raw payload.
func (c *Client) Result(ctx context.Context, jobID string, waitSeconds, maxBytes int) (json.RawMessage, error) {
	return c.callTool(ctx, "kiro_result", map[string]any{
		"job_id": jobID, "wait_seconds": waitSeconds, "max_bytes": maxBytes,
	})
}
