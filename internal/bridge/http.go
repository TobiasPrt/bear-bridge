package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/TobiasPrt/bear-cloud-mcp/internal/access"
	"github.com/TobiasPrt/bear-cloud-mcp/internal/config"
)

const (
	maxBody = 8 << 20
	// VersionHeader tells doctor which version is running.
	VersionHeader = "X-Bear-Bridge-Version"
)

type serverKey struct{}

// Handler is the whole HTTP surface: log, authenticate, then route.
func (b *Bridge) Handler(dir config.Dir, v *access.Verifier, version string) http.Handler {
	mcpHandler := mcp.NewStreamableHTTPHandler(
		func(r *http.Request) *mcp.Server {
			s, _ := r.Context().Value(serverKey{}).(*mcp.Server)
			return s
		},
		&mcp.StreamableHTTPOptions{
			Stateless:    true,
			JSONResponse: true,
			// The tunnel forwards the public Host name to a loopback address,
			// which this protection refuses. The signed assertion, required on
			// every request, covers DNS rebinding.
			DisableLocalhostProtection: true,
			MaxRequestBodyBytes:        maxBody,
			Logger:                     slog.New(slog.DiscardHandler), // could quote a request
		},
	)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w}
		rec.Header().Set("X-Robots-Tag", "noindex, nofollow")
		rec.Header().Set(VersionHeader, version)
		rpc := "-"
		who := caller{kind: "-", agent: cleanAgent(r.UserAgent())}
		reason := "-"
		defer func() {
			if p := recover(); p != nil { // the value could quote a request
				reason = "panic"
				if rec.status == 0 {
					http.Error(rec, "internal error", http.StatusInternalServerError)
				}
			}
			status := rec.status
			if status == 0 {
				status = http.StatusOK
			}
			if reason == "-" && status >= 400 {
				reason = routeFailure(status)
			}
			path := "other"
			if r.URL.Path == "/mcp" {
				path = "/mcp"
			}
			b.log.Info("request", "method", cleanMethod(r.Method), "path", path, "status", status,
				"caller", who.kind, "user_agent", who.agent, "rpc", rpc, "reason", reason)
		}()

		c, err := dir.Load()
		if err != nil {
			reason = err.Error()
			http.Error(rec, "server configuration error", http.StatusInternalServerError)
			return
		}
		kind, refused := v.Verify(r.Header, c)
		if refused != nil {
			reason = refused.Reason
			http.Error(rec, strings.ToLower(http.StatusText(refused.Status)), refused.Status)
			return
		}
		who.kind = kind
		if r.URL.Path != "/mcp" {
			http.NotFound(rec, r)
			return
		}
		rpc = rpcMethod(r)

		instructions := ""
		if strings.Contains(rpc, "initialize") || strings.Contains(rpc, "server/discover") {
			instructions = b.Guide(r.Context(), c)
		}
		s, err := b.server(r.Context(), c, who, instructions, version)
		if err != nil {
			reason = "Bear unavailable"
			http.Error(rec, "Bear is not available", http.StatusServiceUnavailable)
			return
		}
		mcpHandler.ServeHTTP(rec, r.WithContext(context.WithValue(r.Context(), serverKey{}, s)))
	})
}

// guardRequests logs calls of tools that are not offered and ends a panic with
// the request that caused it: go-sdk runs handlers on goroutines of its own,
// where it would end the process.
func (b *Bridge) guardRequests(who caller) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (res mcp.Result, err error) {
			defer func() {
				if p := recover(); p != nil {
					b.log.Error("panic", "rpc", cleanMethod(method))
					res, err = nil, &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: "internal error"}
				}
			}()
			if call, ok := req.(*mcp.CallToolRequest); ok {
				name := call.Params.Name
				_, allowed := rules[name]
				if !allowed && name != historyTool.Name && name != restoreTool.Name {
					if _, known := off[name]; !known {
						name = "unknown"
					}
					b.log.Info("tool", "caller", who.kind, "user_agent", who.agent, "tool", name, "note", "-", "result", "refused: tool is off")
				}
			}
			return next(ctx, method, req)
		}
	}
}

// Serve answers on the configured loopback address until ctx ends.
func (b *Bridge) Serve(ctx context.Context, dir config.Dir, version string) error {
	c, err := dir.Load()
	if err != nil {
		return err
	}
	b.history.Unlock()
	if err := b.history.Init(ctx); err != nil {
		return errors.New("the history folder cannot be used: " + err.Error())
	}
	listener, err := net.Listen("tcp", c.Listen)
	if err != nil {
		return err
	}
	server := &http.Server{
		Handler:           b.Handler(dir, access.NewVerifier(&http.Client{Timeout: 10 * time.Second}), version),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      3 * time.Minute,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          slog.NewLogLogger(slog.DiscardHandler, slog.LevelError),
	}
	b.log.Info("listening", "address", listener.Addr().String(), "version", version)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-ctx.Done()
		// Let a change that has begun finish.
		grace, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = server.Shutdown(grace)
	}()
	if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-stopped
	return nil
}

// routeFailure names a refusal that happened after authentication.
func routeFailure(status int) string {
	switch status {
	case http.StatusNotFound:
		return "no such path"
	case http.StatusMethodNotAllowed:
		return "method not allowed"
	case http.StatusUnsupportedMediaType:
		return "content type is not application/json"
	case http.StatusRequestEntityTooLarge:
		return "body too large"
	default:
		return "refused by MCP transport (Accept, protocol version or message)"
	}
}

var (
	methodName = regexp.MustCompile(`^[A-Za-z0-9_./-]{1,64}$`)
	address    = regexp.MustCompile(`\S*@\S*`)
)

func cleanMethod(s string) string {
	if methodName.MatchString(s) {
		return s
	}
	return "invalid"
}

// cleanAgent shortens the User-Agent. Some clients put a mail address in it.
func cleanAgent(s string) string {
	s = address.ReplaceAllString(s, "[address]")
	if len(s) > 120 {
		s = strings.ToValidUTF8(s[:120], "") + "..."
	}
	return s
}

// rpcMethod returns the JSON-RPC method name(s) of the body, for the log, and
// puts the body back. Nothing else of the body is logged.
func rpcMethod(r *http.Request) string {
	if r.Method != http.MethodPost || r.Body == nil {
		return "-"
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	r.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(body), r.Body), r.Body}
	if err != nil {
		return "-"
	}
	type message struct {
		Method string `json:"method"`
	}
	var batch []message
	if json.Unmarshal(body, &batch) != nil {
		var one message
		if json.Unmarshal(body, &one) != nil {
			return "-"
		}
		batch = []message{one}
	}
	var names []string
	for _, m := range batch {
		if m.Method != "" && len(names) < 5 {
			names = append(names, cleanMethod(m.Method))
		}
	}
	if len(names) == 0 {
		return "-"
	}
	return strings.Join(names, ",")
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	// 1xx responses come before the real status.
	if r.status == 0 && code >= 200 {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

// Unwrap lets http.ResponseController reach Flush on the real writer.
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func (r *statusRecorder) Flush() { _ = http.NewResponseController(r.ResponseWriter).Flush() }
