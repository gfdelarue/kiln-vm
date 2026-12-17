package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/gfdelarue/kiln-vm/internal/api"
	"github.com/gfdelarue/kiln-vm/internal/auth"
	"github.com/gfdelarue/kiln-vm/internal/config"
	"github.com/gfdelarue/kiln-vm/internal/execwire"
	"github.com/gfdelarue/kiln-vm/internal/maintenance"
	"github.com/gfdelarue/kiln-vm/internal/models"
	"github.com/gfdelarue/kiln-vm/internal/store"
)

func TestMaintenanceDrainsAsyncWorkAfterHTTPResponse(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := maintenance.NewService(db)
	h := api.MaintenanceHandler{Service: s}
	finish := make(chan struct{})
	handler := h.Fence(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		maintenance.Go(r.Context(), func() { <-finish })
		w.WriteHeader(http.StatusAccepted)
	}))
	ctx, cancel := context.WithCancel(t.Context())
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, "POST", "/", nil))
	cancel()
	if rec.Code != http.StatusAccepted {
		close(finish)
		t.Fatalf("start status %d", rec.Code)
	}
	req := models.AcquireMaintenanceLeaseRequest{Purpose: "restart"}
	wait, stop := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer stop()
	_, err = s.Acquire(wait, "owner", req)
	close(finish)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("maintenance while request work was active: %v", err)
	}
	drain, cancelDrain := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancelDrain()
	if _, err := s.Acquire(drain, "owner", req); err != nil {
		t.Fatalf("maintenance after request work: %v", err)
	}
}

func TestMaintenanceSurvivesRestartAndGuardsEveryMutation(t *testing.T) {
	dir := t.TempDir()
	open := func() (*store.DB, chi.Router) {
		db, err := store.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		r := chi.NewRouter()
		registerRoutes(r, auth.NewService(db), maintenance.NewService(db), nil, nil, nil)
		return db, r
	}
	db, r := open()
	var token string
	err := auth.NewService(db).Bootstrap(func(value string) error { token = value; return nil })
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path, body, lease string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set(maintenance.LeaseHeader, lease)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s: status %d, want %d", method, path, rec.Code, want)
		}
		return rec
	}
	const endpoint = "/admin/maintenance-lease"
	const body = `{"purpose":"deploy","ttl_seconds":300}`
	unauth := httptest.NewRecorder()
	r.ServeHTTP(unauth, httptest.NewRequest("POST", endpoint, strings.NewReader(body)))
	if unauth.Code != 401 {
		t.Fatalf("unauthorized acquire: %d", unauth.Code)
	}
	request("POST", endpoint, `{"purpose":"update","ttl_seconds":-1}`, "", 400)
	rec := request("POST", endpoint, body, "", 201)
	var lease models.AcquireMaintenanceLeaseResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &lease); err != nil || lease.Token == "" || lease.ID == "" {
		t.Fatal("missing lease credentials")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, r = open()
	defer db.Close()
	request("POST", endpoint, body, "", 409)
	request("DELETE", endpoint, "", "wrong", 403)
	request("GET", "/tokens", "", "", 200)
	err = chi.Walk(r, func(method, path string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if path == endpoint || (method == "GET" && !strings.HasSuffix(path, "/shell") && !strings.Contains(path, "/forward/")) {
			return nil
		}
		path = strings.NewReplacer("{ref}", "ci", "{id}", "owner", "{profile}", "ubuntu", "{port}", "80").Replace(path)
		blocked := request(method, path, "{}", "wrong", 423)
		var problem models.MaintenanceFenceProblem
		if err := json.Unmarshal(blocked.Body.Bytes(), &problem); err != nil || problem.LeaseID != lease.ID || problem.ExpiresAt == nil || !problem.ExpiresAt.Equal(lease.ExpiresAt) || strings.Contains(blocked.Body.String(), lease.Token) {
			t.Fatalf("unexpected maintenance problem for %s %s", method, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	request("POST", "/tokens", `{"name":"first"}`, "", 423)
	request("POST", "/tokens", `{"name":"first"}`, lease.Token, 201)
	request("DELETE", endpoint, "", lease.Token, 204)
	request("POST", "/tokens", `{"name":"second"}`, "", 201)
}

func TestRejectedDuplexExecRespondsBeforeStdinCloses(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := auth.NewService(db)
	token, err := service.CreateToken("test", nil)
	if err != nil {
		t.Fatal(err)
	}
	leases := maintenance.NewService(db)
	if _, err := leases.Acquire(t.Context(), token.ID, models.AcquireMaintenanceLeaseRequest{Purpose: "test"}); err != nil {
		t.Fatal(err)
	}
	r := chi.NewRouter()
	registerRoutes(r, service, leases, nil, nil, nil)
	srv := httptest.NewServer(r)
	defer srv.Close()
	client := srv.Client()
	client.Timeout = 3 * time.Second
	for _, code := range []int{401, 423} {
		body, stdin := io.Pipe()
		defer stdin.Close()
		req, err := http.NewRequest("POST", srv.URL+"/vms/test/exec", body)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", execwire.MediaType)
		if code == 423 {
			req.Header.Set("Authorization", "Bearer "+token.PlainToken)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, err = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		stdin.Close()
		if err != nil || resp.StatusCode != code {
			t.Fatalf("status %d, want %d: %v", resp.StatusCode, code, err)
		}
	}
}

func TestRestartDefersRecoveryUntilMaintenanceAllowsIt(t *testing.T) {
	for _, action := range []string{"release", "holder", "shutdown"} {
		t.Run(action, func(t *testing.T) {
			dir := t.TempDir()
			db, err := store.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			token, err := auth.NewService(db).CreateToken("test", nil)
			if err != nil {
				t.Fatal(err)
			}
			lease, err := maintenance.NewService(db).Acquire(t.Context(), token.ID, models.AcquireMaintenanceLeaseRequest{Purpose: "restart"})
			if err != nil {
				t.Fatal(err)
			}
			cfg := &config.Config{ListenAddr: "127.0.0.1:0", DataDir: dir, ImageBuildDir: filepath.Join(dir, "build"), ProfileImageMode: "local"}
			pending := filepath.Join(cfg.ImageBuildDir, "contexts", "pending")
			if err := os.MkdirAll(pending, 0700); err != nil {
				t.Fatal(err)
			}
			listeners, err := BindListeners(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer listeners.Close()
			srv, err := New(cfg, db, listeners)
			if err != nil {
				t.Fatal(err)
			}
			defer srv.Shutdown(context.Background())
			request := func(method, path, header string, status int) {
				t.Helper()
				req := httptest.NewRequest(method, path, strings.NewReader(`{"name":"maintenance"}`))
				req.Header.Set("Authorization", "Bearer "+token.PlainToken)
				req.Header.Set(maintenance.LeaseHeader, header)
				rec := httptest.NewRecorder()
				srv.httpSrv.Handler.ServeHTTP(rec, req)
				if rec.Code != status {
					t.Fatalf("%s %s status %d, want %d", method, path, rec.Code, status)
				}
			}
			request("GET", "/vms", "", 200)
			request("POST", "/tokens", "", 423)
			if _, err := os.Stat(pending); err != nil {
				t.Fatalf("startup changed staging under lease: %v", err)
			}
			switch action {
			case "shutdown":
				if err := srv.Shutdown(t.Context()); err != nil {
					t.Fatal(err)
				}
				if _, err := os.Stat(pending); err != nil {
					t.Fatalf("shutdown changed pending staging: %v", err)
				}
				return
			case "holder":
				request("POST", "/tokens", lease.Token, 201)
			case "release":
				request("DELETE", "/admin/maintenance-lease", lease.Token, 204)
				deadline := time.Now().Add(5 * time.Second)
				for time.Now().Before(deadline) {
					if _, err := os.Stat(pending); errors.Is(err, os.ErrNotExist) {
						break
					}
					time.Sleep(10 * time.Millisecond)
				}
			}
			if _, err := os.Stat(pending); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("recovery did not run: %v", err)
			}
			if err := os.MkdirAll(pending, 0700); err != nil {
				t.Fatal(err)
			}
			request("POST", "/tokens", lease.Token, 201)
			if _, err := os.Stat(pending); err != nil {
				t.Fatalf("recovery ran twice: %v", err)
			}
		})
	}
}
