package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// MinKeyLength is the shortest access key accepted. The server is meant to be
// reachable from the internet, so the key has to be impossible to guess.
const MinKeyLength = 32

// Options configures New.
type Options struct {
	Store   Store
	Key     string // access key, at least MinKeyLength long
	Version string
	Now     func() time.Time // time.Now if nil
	Logger  *slog.Logger
}

// New returns the HTTP handler: MCP on /mcp, a health check on /healthz.
func New(o Options) http.Handler {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logger == nil {
		o.Logger = slog.New(slog.DiscardHandler)
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "cyclokeeper", Title: "Cyclokeeper", Version: o.Version},
		&mcp.ServerOptions{Instructions: instructions, Capabilities: skillCapabilities()})
	(&tools{store: o.Store, now: o.Now}).register(s)
	registerPage(s)
	s.AddReceivingMiddleware(hideOldTools)
	if err := registerSkill(s); err != nil {
		panic(fmt.Sprintf("skill: %v", err)) // a mistake in the code, caught by any test
	}

	rpc := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, MaxRequestBodyBytes: 1 << 20})

	mux := http.NewServeMux()
	mux.Handle("/mcp", requireKey(o.Key, o.Logger, rpc))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := o.Store.Ping(r.Context()); err != nil {
			o.Logger.Error("health check failed", "err", err)
			http.Error(w, "database unavailable", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ok\n"))
	})
	return mux
}

// requireKey lets a request through only if it carries the key.
func requireKey(key string, log *slog.Logger, next http.Handler) http.Handler {
	want := sha256.Sum256([]byte(key))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header, got := presentedKey(r)
		sum := sha256.Sum256([]byte(got))
		if len(key) < MinKeyLength || subtle.ConstantTimeCompare(sum[:], want[:]) != 1 {
			log.Warn("rejected request without a valid key", "key_header", header, "key_length", len(got),
				"remote", r.RemoteAddr, "forwarded_for", r.Header.Get("X-Forwarded-For"))
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// presentedKey finds the key in the headers assistants commonly use, and says
// which one it was in. Authorization works with or without "Bearer".
func presentedKey(r *http.Request) (header, key string) {
	for _, h := range []string{"Authorization", "X-Api-Key", "X-Auth-Token"} {
		v := strings.TrimSpace(r.Header.Get(h))
		if v == "" {
			continue
		}
		if scheme, token, ok := strings.Cut(v, " "); ok && h == "Authorization" && strings.EqualFold(scheme, "Bearer") {
			v = strings.TrimSpace(token)
		}
		return h, v
	}
	return "none", ""
}
