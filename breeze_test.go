package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReadRoutes(t *testing.T) {
	tests := []struct {
		command string
		params  map[string]string
		want    string
	}{
		{"people", map[string]string{"tag": "42", "offset": "100"}, "/api/people?filter_json=%7B%22tag_contains%22%3A%20%22y_42%22%7D&limit=100&offset=100"},
		{"person", map[string]string{"person_id": "5"}, "/api/people/5?details=0"},
		{"attendance", map[string]string{"instance_id": "5", "details": "true"}, "/api/events/attendance/list?details=true&instance_id=5"},
		{"events", map[string]string{"start": "2026-12-01", "end": "2026-12-31", "category_id": "0"}, "/api/events?category_id=0&end=2026-12-31&limit=500&start=2026-12-01"},
		{"account-log", map[string]string{"action": "person_updated"}, "/api/account/list_log?action=person_updated"},
	}
	for _, test := range tests {
		t.Run(test.command, func(t *testing.T) {
			got, err := route(request{test.command, test.params})
			if err != nil || got != test.want {
				t.Fatalf("route = %q, %v, want %q", got, err, test.want)
			}
		})
	}
}

func TestRouteRejectsUnexpectedMethodsAndParameters(t *testing.T) {
	for _, req := range []request{
		{"people/delete", map[string]string{"person_id": "123"}},
		{"person", map[string]string{"person_id": "delete"}},
		{"person", map[string]string{"person_id": "../delete"}},
		{"person", map[string]string{"person_id": "1?details=1"}},
		{"people", map[string]string{"url": "https://elsewhere.test"}},
		{"people", map[string]string{"limit": "0"}},
		{"events", map[string]string{"start": "2026-12-31", "end": "2026-12-01"}},
		{"event", map[string]string{"instance_id": "1", "schedule_limit": "100"}},
	} {
		if got, err := route(req); err == nil {
			t.Errorf("%+v produced %q", req, got)
		}
	}
}

type transportFunc func(*http.Request) (*http.Response, error)

func (fn transportFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

func TestAPIDoesNotFollowRedirectsOrLeakKey(t *testing.T) {
	const secret = "test-key-should-stay-in-relay"
	api := newBreezeAPI("mychurch", secret)
	calls := 0
	api.client.Transport = transportFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.String() != "https://mychurch.breezechms.com/api/account/summary" ||
			req.Method != http.MethodGet || req.Header.Get("Api-Key") != secret {
			t.Fatal("unexpected upstream request")
		}
		return &http.Response{
			StatusCode: http.StatusFound,
			Header:     http.Header{"Location": {"https://elsewhere.test/"}},
			Body:       io.NopCloser(strings.NewReader(secret)),
		}, nil
	})
	_, err := api.read(context.Background(), request{"check", map[string]string{}})
	if err == nil || !strings.Contains(err.Error(), "redirect") || strings.Contains(err.Error(), secret) || calls != 1 {
		t.Fatalf("unexpected redirect behavior: calls=%d, err=%v", calls, err)
	}
	if _, err := api.response("people", []byte(`{"value":"test-key-should-stay-in-relay"}`)); err == nil {
		t.Fatal("allowed a response containing the API key")
	}
	if _, err := api.response("check", []byte(`{"subdomain":"otherchurch"}`)); err == nil {
		t.Fatal("accepted a different account")
	}
}

func TestDetailedFormFallbackRequiresConfirmedEmptyList(t *testing.T) {
	unexpected := errors.New(unexpectedResponseMessage)
	tests := []struct {
		name      string
		command   string
		firstErr  error
		fallback  string
		secondErr error
		calls     int
		wantErr   error
	}{
		{"empty list", "form-entries", unexpected, "[]", nil, 2, nil},
		{"entries without details", "form-entries", unexpected, `[{"id":"1"}]`, nil, 2, unexpected},
		{"null fallback", "form-entries", unexpected, "null", nil, 2, unexpected},
		{"failed fallback", "form-entries", unexpected, "", errors.New("HTTP 503"), 2, unexpected},
		{"other command", "person", unexpected, "[]", nil, 1, unexpected},
		{"authorization failure", "form-entries", errors.New("HTTP 403"), "[]", nil, 1, nil},
		{"successful details", "form-entries", nil, "", nil, 1, nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			req := request{Command: test.command, Params: map[string]string{"form_id": "42", "details": "1"}}
			const populated = `[{"id":"1","response":{"answer":"yes"}}]`
			calls := 0
			got, err := readWithFormFallback(req, func(probe request) (json.RawMessage, error) {
				calls++
				if calls == 1 {
					if test.firstErr != nil {
						return nil, test.firstErr
					}
					return json.RawMessage(populated), nil
				}
				if probe.Command != req.Command || probe.Params["form_id"] != "42" || probe.Params["details"] != "" {
					t.Fatalf("unexpected fallback request: %+v", probe)
				}
				return json.RawMessage(test.fallback), test.secondErr
			})
			wantErr := test.wantErr
			if test.calls == 1 {
				wantErr = test.firstErr
			}
			if calls != test.calls || err != wantErr || req.Params["details"] != "1" {
				t.Fatalf("got %d calls, error %v and request %+v", calls, err, req)
			}
			if wantErr == nil {
				want := populated
				if calls == 2 {
					want = test.fallback
				}
				if string(got) != want {
					t.Fatalf("got %s, want %s", got, want)
				}
			}
		})
	}
}

func TestRelayAcrossProcesses(t *testing.T) {
	fixture := json.RawMessage(`[{"id":"1","note":"` + strings.Repeat("a", 256<<10) + `"}]`)
	if path := os.Getenv("BREEZE_TEST_SESSION"); path != "" {
		got, err := askSession(context.Background(), path, request{"people", map[string]string{"tag": "9"}})
		if err != nil || string(got) != string(fixture) {
			t.Fatalf("client got %d bytes, error %v", len(got), err)
		}
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	before, err := activeSessions()
	if err != nil {
		t.Fatal(err)
	}
	ready := make(chan struct{})
	stopped := make(chan error, 1)
	go func() {
		stopped <- runRelay(ctx, func(_ context.Context, req request) (json.RawMessage, error) {
			if req.Params["tag"] != "9" {
				return nil, errors.New("unexpected request")
			}
			return fixture, nil
		}, func() { close(ready) })
	}()
	select {
	case <-ready:
	case err := <-stopped:
		t.Fatalf("relay startup: %v", err)
	case <-ctx.Done():
		t.Fatal("relay failed to become ready")
	}
	paths, err := activeSessions()
	if err != nil {
		t.Fatal(err)
	}
	var directory string
	for _, path := range paths {
		known := false
		for _, previous := range before {
			known = known || path == previous
		}
		if !known {
			directory = path
			break
		}
	}
	if directory == "" {
		t.Fatal("could not discover the running relay")
	}
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRelayAcrossProcesses$")
	child.Env = append(os.Environ(), "BREEZE_TEST_SESSION="+directory)
	if output, err := child.CombinedOutput(); err != nil {
		t.Fatalf("client process: %v\n%s", err, output)
	}
	entries, err := os.ReadDir(directory)
	if err != nil || len(entries) != 1 || entries[0].Name() != "active" {
		t.Fatalf("unexpected artifacts after query: %v, %v", entries, err)
	}
	cancel()
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(directory, "active")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("relay was not cleaned up: %v", err)
	}
}
