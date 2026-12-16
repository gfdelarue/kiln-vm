package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/gfdelarue/kiln-vm/internal/auth"
	"github.com/gfdelarue/kiln-vm/internal/execwire"
	"github.com/gfdelarue/kiln-vm/internal/maintenance"
	"github.com/gfdelarue/kiln-vm/internal/models"
	"github.com/gfdelarue/kiln-vm/internal/store"
)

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
