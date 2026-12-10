package platforms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/forria/plata/internal/config"
)

// h1TestConfig is a fast default: tight pagination to exercise page
// walks, no real pacing (the pause seam records intervals instead).
func h1TestConfig(pageSize int) config.H1Config {
	return config.H1Config{
		Enabled:               true,
		RequestTimeoutSeconds: 2,
		PageSize:              pageSize,
		MaxPages:              3,
		ScopePaceSeconds:      0.01,
		HacktivityDigestLimit: 2,
	}
}

// recordingPause captures the pacing intervals the client requested.
type recordingPause struct {
	mu        sync.Mutex
	intervals []time.Duration
}

func (r *recordingPause) pause(_ context.Context, d time.Duration) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.intervals = append(r.intervals, d)
	return nil
}

func (r *recordingPause) requested() []time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]time.Duration(nil), r.intervals...)
}

// newTestH1 wires the client at an httptest server. The handler runs
// through a fresh requestLog the function returns, so callers that need
// request history must wrap their handler with the returned log's wrap
// method before passing it in; use newTestH1Wrapped for that.
func newTestH1(t *testing.T, cfg config.H1Config, handler http.Handler) (
	*H1Platform, *recordingPause, *requestLog,
) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	pause := &recordingPause{}
	log := &requestLog{}
	platform := NewH1(cfg, config.H1Secret{Identifier: "user", Token: "tok"})
	platform.http = server.Client()
	platform.baseURL = server.URL
	platform.pause = pause.pause
	return platform, pause, log
}

// newTestH1Wrapped builds the platform with the handler wrapped in its
// own request log: callers get the platform, the pause recorder, and
// the log holding every request the server received.
func newTestH1Wrapped(t *testing.T, cfg config.H1Config,
	build func(log *requestLog) http.Handler,
) (*H1Platform, *recordingPause, *requestLog) {
	var log *requestLog
	var platform *H1Platform
	var pause *recordingPause
	// The handler needs the log before newTestH1 creates it, so build
	// in two steps: reserve the log, then construct against it.
	log = &requestLog{}
	platform, pause, _ = newTestH1(t, cfg, build(log))
	return platform, pause, log
}

// requestLog records method, path, and query of every request through
// the wrapping handler.
type requestLog struct {
	mu      sync.Mutex
	methods []string
	paths   []string
	queries []string
}

func (l *requestLog) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		l.mu.Lock()
		l.methods = append(l.methods, r.Method)
		l.paths = append(l.paths, r.URL.Path)
		l.queries = append(l.queries, r.URL.RawQuery)
		l.mu.Unlock()
		next.ServeHTTP(w, r)
	})
}

func (l *requestLog) snapshot() (methods, paths, queries []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.methods...),
		append([]string(nil), l.paths...),
		append([]string(nil), l.queries...)
}

// programPayload renders one JSON:API program item. The policy and
// profile_picture attributes ride along so the projection's strip is
// exercised on every program-based test.
func programPayload(handle string, bounty bool) string {
	return fmt.Sprintf(
		`{"attributes":{"handle":%q,"name":"%s","submission_state":"open",`+
			`"offers_bounties":%t,"currency":"USD","started_accepting_at":"2026-01-31T00:00:00Z",`+
			`"policy":"long markdown","profile_picture":"https://example.com/p.png"}}`,
		handle, handle+" name", bounty)
}

func programPage(handles ...string) string {
	items := make([]string, 0, len(handles))
	for _, handle := range handles {
		items = append(items, programPayload(handle, true))
	}
	return `{"data":[` + strings.Join(items, ",") + `]}`
}

func TestProgramsPaginatesUntilShortPage(t *testing.T) {
	platform, _, reqLog := newTestH1Wrapped(t, h1TestConfig(2),
		func(log *requestLog) http.Handler {
			return log.wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Query().Get("page[number]") {
				case "1":
					_, _ = w.Write([]byte(programPage("alpha", "beta")))
				case "2":
					_, _ = w.Write([]byte(programPage("gamma")))
				default:
					_, _ = w.Write([]byte(`{"data":[]}`))
				}
			}))
		})

	programs, err := platform.Programs(context.Background())
	if err != nil {
		t.Fatalf("Programs: %v", err)
	}
	if len(programs) != 3 {
		t.Fatalf("programs = %d, want 3", len(programs))
	}
	if programs[0].Handle != "alpha" || programs[2].Handle != "gamma" {
		t.Fatalf("projection wrong: %+v", programs)
	}
	if !programs[0].OffersBounties || programs[0].Currency == nil ||
		*programs[0].Currency != "USD" {
		t.Fatalf("common fields lost: %+v", programs[0])
	}
	var extra struct {
		Handle string `json:"handle"`
	}
	if err := json.Unmarshal(programs[0].Extra, &extra); err != nil {
		t.Fatalf("extra not raw JSON: %v", err)
	}
	if extra.Handle != "alpha" {
		t.Fatalf("extra payload wrong: %s", programs[0].Extra)
	}
	var extraFields map[string]json.RawMessage
	if err := json.Unmarshal(programs[0].Extra, &extraFields); err != nil {
		t.Fatalf("extra not an object: %v", err)
	}
	for _, name := range strippedAttributeNames {
		if _, ok := extraFields[name]; ok {
			t.Fatalf("extra must not carry %q: %s", name, programs[0].Extra)
		}
	}
	_, _, queries := reqLog.snapshot()
	// Two pages: page 1 is full (2 of 2), page 2 is short (1 of 2) and
	// stops the walk before the empty confirmation page.
	if len(queries) != 2 {
		t.Fatalf("requests = %d, want 2 pages", len(queries))
	}
	if !strings.Contains(queries[0], "page[size]=2") {
		t.Fatalf("page size missing: %q", queries[0])
	}
}

func TestProgramsExhaustsMaxPagesLoudly(t *testing.T) {
	platform, _, _ := newTestH1(t, h1TestConfig(2),
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(programPage("alpha", "beta")))
		}))
	_, err := platform.Programs(context.Background())
	if !errors.Is(err, ErrPaginationExhausted) {
		t.Fatalf("pagination exhaustion must fail loudly: %v", err)
	}
}

func TestProgramWithoutHandleFailsLoudly(t *testing.T) {
	platform, _, _ := newTestH1(t, h1TestConfig(2),
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"data":[{"attributes":{"name":"no handle"}}]}`))
		}))
	_, err := platform.Programs(context.Background())
	if err == nil || !strings.Contains(err.Error(), "without handle") {
		t.Fatalf("missing handle must fail the fetch: %v", err)
	}
}

func TestHealthDistinguishesAuthFromTransport(t *testing.T) {
	unauthorized := httptest.NewServer(
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		}))
	defer unauthorized.Close()
	platform := NewH1(h1TestConfig(100), config.H1Secret{})
	platform.baseURL = unauthorized.URL

	health, err := platform.Health(context.Background())
	if err != nil {
		t.Fatalf("Health: %v", err)
	}
	if !health.Reachable || health.Authenticated {
		t.Fatalf("401 must read reachable-but-unauthenticated: %+v", health)
	}

	broken := NewH1(h1TestConfig(100), config.H1Secret{})
	broken.baseURL = "http://127.0.0.1:1"
	health, err = broken.Health(context.Background())
	if err != nil {
		t.Fatalf("Health transport: %v", err)
	}
	if health.Reachable || health.Authenticated {
		t.Fatalf("transport failure must read unreachable: %+v", health)
	}
}

func TestAuthErrorSurfacesFor401And403(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		server := httptest.NewServer(
			http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(status)
			}))
		platform := NewH1(h1TestConfig(100), config.H1Secret{})
		platform.baseURL = server.URL
		_, err := platform.Programs(context.Background())
		server.Close()
		var authErr *AuthError
		if !errors.As(err, &authErr) {
			t.Fatalf("status %d must surface AuthError, got %v", status, err)
		}
		if strings.Contains(strings.ToLower(err.Error()), "tok") {
			t.Fatalf("error echoed credentials: %v", err)
		}
	}
}

func TestROEComposesThreeCalls(t *testing.T) {
	// The live single-program endpoint returns the JSON:API resource
	// bare: id/type/attributes at top level, no data envelope.
	detail := `{"id":"1","type":"program","attributes":{"handle":"example",` +
		`"name":"example name","submission_state":"open","offers_bounties":true,` +
		`"currency":"USD","policy":"# Program rules","profile_picture":"https://example.com/p.png"}}`
	platform, pause, reqLog := newTestH1Wrapped(t, h1TestConfig(2),
		func(log *requestLog) http.Handler {
			return log.wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/v1/hackers/programs/example":
					_, _ = w.Write([]byte(detail))
				case strings.HasSuffix(r.URL.Path, "/structured_scopes"):
					if r.URL.Query().Get("page[number]") == "1" {
						_, _ = w.Write([]byte(`{"data":[` +
							`{"attributes":{"asset_identifier":"example.com","asset_type":"URL",` +
							`"eligible_for_bounty":true,"eligible_for_submission":true,` +
							`"max_severity":"critical","instruction":"in scope"}},` +
							`{"attributes":{"asset_identifier":"*.example.com","eligible_for_bounty":false,` +
							`"eligible_for_submission":true}}]}`))
						return
					}
					_, _ = w.Write([]byte(`{"data":[]}`))
				case r.URL.Path == "/v1/hackers/hacktivity":
					// Shape verified against the live API: the id is a
					// JSON number, the feed carries non-report entries,
					// and the report link ships in attributes.url.
					_, _ = w.Write([]byte(`{"data":[` +
						`{"id":111,"type":"hacktivity_item","attributes":{` +
						`"title":"xss in admin","severity_rating":"critical",` +
						`"total_awarded_amount":1500.5,` +
						`"disclosed_at":"2026-06-01T00:00:00Z",` +
						`"url":"https://hackerone.com/reports/111"}},` +
						`{"id":222,"type":"hacktivity_item","attributes":{` +
						`"title":"idor","severity_rating":"high",` +
						`"disclosed_at":"2026-05-01T00:00:00Z"}},` +
						`{"id":333,"type":"hacktivity_item","attributes":{` +
						`"severity_rating":"low"}}]}`))
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
		})

	document, err := platform.ROE(context.Background(), "example")
	if err != nil {
		t.Fatalf("ROE: %v", err)
	}
	if document.Meta.Handle != "example" || !document.Meta.OffersBounties {
		t.Fatalf("meta wrong: %+v", document.Meta)
	}
	if len(document.Scope) != 2 {
		t.Fatalf("scope = %d entries, want 2", len(document.Scope))
	}
	if document.Scope[0].Identifier != "example.com" ||
		!document.Scope[0].BountyEligible || document.Scope[0].MaxSeverity == nil ||
		*document.Scope[0].MaxSeverity != "critical" {
		t.Fatalf("scope projection wrong: %+v", document.Scope[0])
	}
	if document.Scope[1].MaxSeverity != nil || document.Scope[1].Instruction != nil {
		t.Fatalf("nil fields must stay nil: %+v", document.Scope[1])
	}
	if len(document.Hacktivity) != 2 {
		t.Fatalf("hacktivity = %d, want 2 reports with the title-less entry skipped",
			len(document.Hacktivity))
	}
	if document.Hacktivity[0].Severity == nil ||
		*document.Hacktivity[0].Severity != "critical" {
		t.Fatalf("severity_rating lost: %+v", document.Hacktivity[0])
	}
	if document.Hacktivity[1].Severity == nil ||
		*document.Hacktivity[1].Severity != "high" {
		t.Fatalf("severity_rating lost: %+v", document.Hacktivity[1])
	}
	if document.Hacktivity[0].URL != "https://hackerone.com/reports/111" {
		t.Fatalf("attributes.url must win when present: %q", document.Hacktivity[0].URL)
	}
	if document.Hacktivity[1].URL != reportBaseURL+"222" {
		t.Fatalf("numeric id must build the link when url is absent: %q",
			document.Hacktivity[1].URL)
	}
	if document.Hacktivity[0].Awarded == nil || *document.Hacktivity[0].Awarded != 1500.5 {
		t.Fatalf("awarded amount lost: %+v", document.Hacktivity[0])
	}
	if document.Hacktivity[1].Awarded != nil {
		t.Fatalf("absent amount must stay nil: %+v", document.Hacktivity[1])
	}
	if document.Policy == nil || *document.Policy != "# Program rules" {
		t.Fatalf("policy must come from the detail attributes: %v", document.Policy)
	}
	var metaExtra map[string]json.RawMessage
	if err := json.Unmarshal(document.Meta.Extra, &metaExtra); err != nil {
		t.Fatalf("meta extra not an object: %v", err)
	}
	for _, name := range strippedAttributeNames {
		if _, ok := metaExtra[name]; ok {
			t.Fatalf("meta extra must not carry %q: %s", name, document.Meta.Extra)
		}
	}

	methods, paths, queries := reqLog.snapshot()
	if len(methods) != 4 {
		t.Fatalf("requests = %d, want detail + 2 scope pages + hacktivity", len(methods))
	}
	if paths[0] != "/v1/hackers/programs/example" {
		t.Fatalf("meta must come from the single-program endpoint: %q", paths[0])
	}
	if !strings.Contains(queries[3], "team_handle%3Aexample+AND+disclosed%3Atrue") {
		t.Fatalf("team filter missing or not exact: %q", queries[3])
	}
	if !strings.Contains(queries[3], "page[size]=2") {
		t.Fatalf("digest limit not applied: %q", queries[3])
	}
	if len(pause.requested()) == 0 {
		t.Fatal("scope pacing never engaged")
	}
}

func TestProjectReportTolerantID(t *testing.T) {
	tests := []struct {
		name    string
		item    string
		wantURL string
		wantErr bool
	}{
		{"numeric id", `{"id":111,"attributes":{"title":"t"}}`, reportBaseURL + "111", false},
		{"string id", `{"id":"111","attributes":{"title":"t"}}`, reportBaseURL + "111", false},
		{"id is an array", `{"id":[111],"attributes":{"title":"t"}}`, "", true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			report, err := projectReport(json.RawMessage(test.item))
			if (err != nil) != test.wantErr {
				t.Fatalf("projectReport error = %v, wantErr = %v", err, test.wantErr)
			}
			if err != nil {
				return
			}
			if report.URL != test.wantURL {
				t.Fatalf("url = %q, want %q", report.URL, test.wantURL)
			}
		})
	}
}

func TestROEHacktivityMalformedItemFailsLoudly(t *testing.T) {
	platform, _, _ := newTestH1(t, h1TestConfig(2),
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/hacktivity") {
				_, _ = w.Write([]byte(`{"data":[{"id":[1],"attributes":{"title":"t"}}]}`))
				return
			}
			_, _ = w.Write([]byte(detailPayload("example")))
		}))
	_, err := platform.ROE(context.Background(), "example")
	if err == nil {
		t.Fatal("malformed hacktivity item must fail the fetch, not emit an empty row")
	}
	if !strings.Contains(err.Error(), "hacktivity item 0") {
		t.Fatalf("error must name the offending item: %v", err)
	}
}

func TestROEUnknownHandleRefused(t *testing.T) {
	platform, _, _ := newTestH1(t, h1TestConfig(2),
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/hackers/programs/ghost" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
		}))
	_, err := platform.ROE(context.Background(), "ghost")
	if !errors.Is(err, ErrUnknownProgram) {
		t.Fatalf("404 must refuse as unknown program: %v", err)
	}
}

// TestROESubresource404IsNotUnknownProgram pins the 404 mapping split:
// only the detail call's 404 means the program does not exist. A 404 on
// the scope or hacktivity endpoint must surface as a plain transport
// failure naming the endpoint, never as the unknown-program sentinel.
func TestROESubresource404IsNotUnknownProgram(t *testing.T) {
	for _, subPath := range []string{"/structured_scopes", "/hacktivity"} {
		platform, _, _ := newTestH1(t, h1TestConfig(2),
			http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, subPath) {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				_, _ = w.Write([]byte(detailPayload("example")))
			}))
		_, err := platform.ROE(context.Background(), "example")
		if err == nil {
			t.Fatalf("sub-resource 404 on %s must fail", subPath)
		}
		if errors.Is(err, ErrUnknownProgram) {
			t.Fatalf("sub-resource 404 on %s must not read as unknown program: %v",
				subPath, err)
		}
		if !strings.Contains(err.Error(), "HTTP 404") {
			t.Fatalf("sub-resource 404 on %s must name the endpoint: %v", subPath, err)
		}
	}
}

func TestROEInvalidHandleRejectedBeforeNetwork(t *testing.T) {
	platform, _, _ := newTestH1(t, h1TestConfig(2),
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			t.Fatal("invalid handle must not reach the network")
		}))
	if _, err := platform.ROE(context.Background(), "../etc"); err == nil {
		t.Fatal("invalid handle must be rejected")
	}
}

func TestScopePacingSpacesRequests(t *testing.T) {
	pace := 100 * time.Millisecond
	cfg := h1TestConfig(2)
	cfg.ScopePaceSeconds = pace.Seconds()

	platform, _, _ := newTestH1(t, cfg,
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Page 1 returns a full page (2 of 2) so the walk continues
			// to page 2; page 2 is short and stops it. The hacktivity
			// list endpoint returns a data array, not the detail
			// envelope.
			switch {
			case strings.HasSuffix(r.URL.Path, "/structured_scopes"):
				switch r.URL.Query().Get("page[number]") {
				case "1":
					_, _ = w.Write([]byte(`{"data":[` +
						`{"attributes":{"asset_identifier":"example.com","eligible_for_bounty":true}},` +
						`{"attributes":{"asset_identifier":"*.example.com","eligible_for_bounty":false}}]}`))
				default:
					_, _ = w.Write([]byte(`{"data":[]}`))
				}
			case strings.HasSuffix(r.URL.Path, "/hacktivity"):
				_, _ = w.Write([]byte(`{"data":[]}`))
			default:
				_, _ = w.Write([]byte(detailPayload("example")))
			}
		}))
	// Real pause: two scope pages must take at least one pace interval.
	platform.pause = sleepContext

	started := time.Now()
	if _, err := platform.ROE(context.Background(), "example"); err != nil {
		t.Fatalf("ROE: %v", err)
	}
	if elapsed := time.Since(started); elapsed < pace {
		t.Fatalf("two scope pages completed in %v, pacing did not engage", elapsed)
	}
}

func detailPayload(handle string) string {
	return `{"id":"1","type":"program","attributes":{"handle":"` + handle + `"}}`
}
