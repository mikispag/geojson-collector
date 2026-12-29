package server

import (
	"bytes"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mikispag/geojson-collector/internal/config"
	"github.com/mikispag/geojson-collector/internal/storage"
)

func newTestDaemon(t *testing.T, token string, logs io.Writer) *Daemon {
	t.Helper()
	mgr, err := storage.NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mgr.Close() })
	cfg := config.DefaultConfig()
	cfg.AuthToken = token
	return NewDaemon(cfg, mgr, log.New(logs, "", 0))
}

func serve(d *Daemon, method, target string, body io.Reader) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	d.httpServer.Handler.ServeHTTP(response, httptest.NewRequest(method, target, body))
	return response
}

func TestRequestLogEscapesUntrustedPath(t *testing.T) {
	var logs bytes.Buffer
	d := newTestDaemon(t, "secret", &logs)
	serve(d, http.MethodGet, "/x%0a[ERROR]%20forged%20entry%1b[2J", nil)
	if strings.Count(logs.String(), "\n") != 1 || strings.Contains(logs.String(), "\x1b") {
		t.Errorf("request path forged log output: %q", logs.String())
	}
}

func TestOversizedBodyReturns413(t *testing.T) {
	d := newTestDaemon(t, "", io.Discard)
	response := serve(d, http.MethodPost, "/api", strings.NewReader(strings.Repeat(" ", maxBodyBytes+1)))
	if response.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("status=%d, want 413", response.Code)
	}
}

func TestProtocolHeaders(t *testing.T) {
	d := newTestDaemon(t, "secret", io.Discard)
	if response := serve(d, http.MethodPost, "/api", strings.NewReader("{}")); response.Code != http.StatusUnauthorized || response.Header().Get("WWW-Authenticate") != "Bearer" {
		t.Errorf("unauthorized: status=%d headers=%v", response.Code, response.Header())
	}
	if response := serve(d, http.MethodDelete, "/api", nil); response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") != "GET, HEAD, POST" {
		t.Errorf("method not allowed: status=%d headers=%v", response.Code, response.Header())
	}
	if response := serve(d, http.MethodHead, "/api", nil); response.Code != http.StatusOK {
		t.Errorf("HEAD health check: status=%d", response.Code)
	}
}

// net/http starts WriteTimeout once headers are read, so it also has to cover
// the time spent receiving the body and storing it.
func TestWriteTimeoutCoversBodyRead(t *testing.T) {
	s := newTestDaemon(t, "", io.Discard).httpServer
	if s.WriteTimeout <= s.ReadTimeout {
		t.Errorf("WriteTimeout %v leaves no time to respond after ReadTimeout %v", s.WriteTimeout, s.ReadTimeout)
	}
}
