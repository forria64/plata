package platforms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/forria/plata/internal/config"
)

// baseURL is the HackerOne Hacker API root.
const baseURL = "https://api.hackerone.com"

// maxBodyBytes bounds one API response body: a broken endpoint cannot
// stream unbounded bytes into the process.
const maxBodyBytes = 32 << 20

// reportBaseURL prefixes the disclosed-report links.
const reportBaseURL = "https://hackerone.com/reports/"

// hacktivityTeamFilter is the exact team filter. The documented field
// is `team`; `team_handle` is the exact-match variant verified against
// the live API after `team` was observed fuzzy-matching display names
// and leaking other programs' reports.
const hacktivityTeamFilter = "team_handle:%s AND disclosed:true"

// userAgent identifies the server to the API.
const userAgent = "github.com/forria/plata (bug-bounty-engagement-logging)"

// H1Platform is the HackerOne implementation of Platform. Everything
// vendor-specific lives here: basic auth, page-number pagination, the
// structured-scope pacing, and the common-field projection.
type H1Platform struct {
	http    *http.Client
	cfg     config.H1Config
	creds   config.H1Secret
	pause   func(context.Context, time.Duration) error
	nowFn   func() time.Time
	baseURL string

	// scopeMu and lastScopeRequest serialize the structured-scope
	// pacing: the endpoint allows 50 requests per minute.
	scopeMu          sync.Mutex
	lastScopeRequest time.Time
}

// NewH1 builds the HackerOne platform.
func NewH1(cfg config.H1Config, creds config.H1Secret) *H1Platform {
	return &H1Platform{
		http: &http.Client{
			Timeout: time.Duration(cfg.RequestTimeoutSeconds * float64(time.Second)),
		},
		cfg:     cfg,
		creds:   creds,
		pause:   sleepContext,
		nowFn:   time.Now,
		baseURL: baseURL,
	}
}

// Name is the platform identifier.
func (h *H1Platform) Name() string { return "h1" }

// Health verifies the configured credentials live against the reports
// endpoint. 401/403 means the platform answered but rejected the
// credentials; any other non-200 is a platform-side condition recorded
// in the detail. Only a transport failure reads unreachable.
func (h *H1Platform) Health(ctx context.Context) (Health, error) {
	healthPath := "/v1/hackers/me/reports?page[number]=1&page[size]=1"
	if _, err := h.get(ctx, healthPath); err != nil {
		var authErr *AuthError
		if errors.As(err, &authErr) {
			return Health{Reachable: true, Authenticated: false,
				Detail: authErr.Detail}, nil
		}
		return Health{Reachable: false, Authenticated: false,
			Detail: err.Error()}, nil
	}
	return Health{Reachable: true, Authenticated: true,
		Detail: "credentials accepted"}, nil
}

// Programs fetches every public program through full pagination. Each
// item projects to the common fields with the raw attribute payload in
// Extra. Exhausting MaxPages without an empty page fails loudly instead
// of truncating.
func (h *H1Platform) Programs(ctx context.Context) ([]Program, error) {
	var programs []Program
	for page := 1; page <= h.cfg.MaxPages; page++ {
		items, err := h.listPage(ctx,
			fmt.Sprintf("/v1/hackers/programs?page[number]=%d&page[size]=%d",
				page, h.cfg.PageSize))
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			program, err := projectProgram(item)
			if err != nil {
				return nil, err
			}
			program.Platform = h.Name()
			programs = append(programs, program)
		}
		if len(items) < h.cfg.PageSize {
			return programs, nil
		}
	}
	return nil, fmt.Errorf("programs pagination did not terminate within %d pages: %w",
		h.cfg.MaxPages, ErrPaginationExhausted)
}

// ROE composes one program's Rules of Engagement (ROE) document from
// three pure API calls: the single-program detail for meta, the paced
// structured scopes, and the disclosed-report digest. A 404 on the
// detail call refuses as ErrUnknownProgram; a 404 on a sub-resource
// call is a transport failure naming the endpoint, since the program
// itself already proved it exists. The document never reads the store:
// caching happens in the core.
func (h *H1Platform) ROE(ctx context.Context, handle string) (ROE, error) {
	if !ValidateHandle(handle) {
		return ROE{}, fmt.Errorf("invalid program handle %q", handle)
	}

	document := ROE{Platform: h.Name(), Handle: handle}

	metaBody, err := h.getKnown(ctx, "/v1/hackers/programs/"+handle, true)
	if err != nil {
		return ROE{}, err
	}
	// The detail endpoint returns the JSON:API resource bare - a top
	// level object with id/type/attributes, no data envelope (verified
	// against the live API; the list endpoint wraps items in data, the
	// single-program endpoint does not). projectProgram reads the
	// attributes wrapper directly.
	meta, err := projectProgram(metaBody)
	if err != nil {
		return ROE{}, fmt.Errorf("program detail: %w", err)
	}
	meta.Platform = h.Name()
	document.Meta = meta
	document.Policy = detailPolicy(metaBody)

	scope, err := h.scopes(ctx, handle)
	if err != nil {
		return ROE{}, err
	}
	document.Scope = scope

	reports, err := h.hacktivity(ctx, handle)
	if err != nil {
		return ROE{}, err
	}
	document.Hacktivity = reports

	return document, nil
}

// scopes walks the structured-scope pages with the pacing floor between
// requests (the endpoint allows 50 per minute).
func (h *H1Platform) scopes(ctx context.Context, handle string) ([]ScopeAsset, error) {
	var assets []ScopeAsset
	for page := 1; page <= h.cfg.MaxPages; page++ {
		if err := h.paceScopes(ctx); err != nil {
			return nil, err
		}
		items, err := h.listPage(ctx, fmt.Sprintf(
			"/v1/hackers/programs/%s/structured_scopes?page[number]=%d&page[size]=%d",
			handle, page, h.cfg.PageSize))
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			asset, err := projectScopeAsset(item)
			if err != nil {
				return nil, err
			}
			assets = append(assets, asset)
		}
		if len(items) < h.cfg.PageSize {
			return assets, nil
		}
	}
	return nil, fmt.Errorf("scope pagination did not terminate within %d pages: %w",
		h.cfg.MaxPages, ErrPaginationExhausted)
}

// paceScopes sleeps the configured floor since the last scope request.
// The pause seam makes the pacing observable in tests.
func (h *H1Platform) paceScopes(ctx context.Context) error {
	h.scopeMu.Lock()
	defer h.scopeMu.Unlock()
	pace := time.Duration(h.cfg.ScopePaceSeconds * float64(time.Second))
	if !h.lastScopeRequest.IsZero() {
		if elapsed := h.nowFn().Sub(h.lastScopeRequest); elapsed < pace {
			if err := h.pause(ctx, pace-elapsed); err != nil {
				return err
			}
		}
	}
	h.lastScopeRequest = h.nowFn()
	return nil
}

// hacktivity fetches one page of disclosed reports with the exact team
// filter. The queryString parameter is documented as required, and the
// server always composes it.
func (h *H1Platform) hacktivity(ctx context.Context, handle string) ([]Report, error) {
	query := fmt.Sprintf(hacktivityTeamFilter, handle)
	items, err := h.listPage(ctx, fmt.Sprintf(
		"/v1/hackers/hacktivity?page[number]=1&page[size]=%d&queryString=%s",
		h.cfg.HacktivityDigestLimit, url.QueryEscape(query)))
	if err != nil {
		return nil, err
	}
	reports := make([]Report, 0, len(items))
	for index, item := range items {
		report, err := projectReport(item)
		if err != nil {
			return nil, fmt.Errorf("hacktivity item %d: %w", index, err)
		}
		if report.Title == nil {
			// The feed also carries entries that are not disclosed
			// reports; the digest keeps reports only.
			continue
		}
		reports = append(reports, report)
	}
	return reports, nil
}

// get performs one authenticated GET and returns the body. 401/403
// surface as AuthError, 404 as ErrUnknownProgram, anything else as a
// plain error with the response snippet.
func (h *H1Platform) get(ctx context.Context, pathWithQuery string) ([]byte, error) {
	return h.getKnown(ctx, pathWithQuery, false)
}

// getKnown is get with the 404 mapping controlled: notKnown maps a 404
// to ErrUnknownProgram (the program does not exist), while the false
// form keeps it a plain transport failure (the program exists but a
// sub-resource refused).
func (h *H1Platform) getKnown(
	ctx context.Context, pathWithQuery string, notKnown bool,
) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		h.baseURL+pathWithQuery, nil)
	if err != nil {
		return nil, fmt.Errorf("building request: %w", err)
	}
	req.SetBasicAuth(h.creds.Identifier, h.creds.Token)
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")

	res, err := h.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", pathOf(pathWithQuery), err)
	}
	defer func() { _ = res.Body.Close() }()

	body, readErr := io.ReadAll(io.LimitReader(res.Body, maxBodyBytes))
	if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
		return nil, &AuthError{
			StatusCode: res.StatusCode,
			Detail:     "check the platform credentials in the secrets file",
		}
	}
	if res.StatusCode == http.StatusNotFound {
		if notKnown {
			return nil, fmt.Errorf("%s: %w", pathOf(pathWithQuery), ErrUnknownProgram)
		}
		return nil, fmt.Errorf("%s: HTTP 404", pathOf(pathWithQuery))
	}
	if res.StatusCode != http.StatusOK {
		detail := http.StatusText(res.StatusCode)
		if snippet := strings.TrimSpace(string(body)); snippet != "" {
			detail = snippet
			if len(detail) > 200 {
				detail = detail[:200]
			}
		}
		return nil, fmt.Errorf("%s: HTTP %d: %s",
			pathOf(pathWithQuery), res.StatusCode, detail)
	}
	if readErr != nil {
		return nil, fmt.Errorf("%s: body: %w", pathOf(pathWithQuery), readErr)
	}
	return body, nil
}

// listPage GETs one paginated endpoint and decodes its data array.
func (h *H1Platform) listPage(ctx context.Context, pathWithQuery string) ([]json.RawMessage, error) {
	body, err := h.get(ctx, pathWithQuery)
	if err != nil {
		return nil, err
	}
	var payload struct {
		Data []json.RawMessage `json:"data"`
	}
	if err := decodeJSON(body, &payload); err != nil {
		return nil, fmt.Errorf("%s: %w", pathOf(pathWithQuery), err)
	}
	return payload.Data, nil
}

func pathOf(pathWithQuery string) string {
	if idx := strings.IndexByte(pathWithQuery, '?'); idx >= 0 {
		return pathWithQuery[:idx]
	}
	return pathWithQuery
}

// programItem is the JSON:API resource shape the list and detail
// endpoints share.
type programItem struct {
	Attributes struct {
		Handle             *string `json:"handle"`
		Name               *string `json:"name"`
		SubmissionState    *string `json:"submission_state"`
		OffersBounties     bool    `json:"offers_bounties"`
		Currency           *string `json:"currency"`
		StartedAcceptingAt *string `json:"started_accepting_at"`
	} `json:"attributes"`
}

// projectProgram reduces one raw program item to the common projection.
// A program without a handle is an API contract break, not a skippable
// row: it fails the fetch loudly.
func projectProgram(item json.RawMessage) (Program, error) {
	var parsed programItem
	if err := json.Unmarshal(item, &parsed); err != nil {
		return Program{}, fmt.Errorf("decoding program: %w", err)
	}
	if parsed.Attributes.Handle == nil || *parsed.Attributes.Handle == "" {
		return Program{}, fmt.Errorf("program without handle in API response")
	}
	return Program{
		Handle:             *parsed.Attributes.Handle,
		Name:               parsed.Attributes.Name,
		SubmissionState:    parsed.Attributes.SubmissionState,
		OffersBounties:     parsed.Attributes.OffersBounties,
		Currency:           parsed.Attributes.Currency,
		StartedAcceptingAt: parsed.Attributes.StartedAcceptingAt,
		Extra:              stripAttributes(compactAttributes(item)),
	}, nil
}

// compactAttributes extracts the attributes object from the raw item so
// Extra carries the platform-specific payload without the JSON:API
// envelope.
func compactAttributes(item json.RawMessage) json.RawMessage {
	var envelope struct {
		Attributes json.RawMessage `json:"attributes"`
	}
	if err := json.Unmarshal(item, &envelope); err != nil || len(envelope.Attributes) == 0 {
		return nil
	}
	return envelope.Attributes
}

// strippedAttributeNames are the attributes plata never serves: the
// multi-KB policy markdown, which belongs to the ROE document's Policy
// field, and the profile picture URL, which is cosmetic platform noise.
// Stripping at projection keeps the payload out of the program cache
// and off every list_programs response.
var strippedAttributeNames = []string{"policy", "profile_picture"}

// stripAttributes removes the stripped attribute names from one
// attributes object. A payload that is not an object passes through
// untouched.
func stripAttributes(extra json.RawMessage) json.RawMessage {
	if len(extra) == 0 {
		return extra
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(extra, &fields); err != nil {
		return extra
	}
	stripped := false
	for _, name := range strippedAttributeNames {
		if _, ok := fields[name]; ok {
			delete(fields, name)
			stripped = true
		}
	}
	if !stripped {
		return extra
	}
	data, err := json.Marshal(fields)
	if err != nil {
		return extra
	}
	return data
}

// detailPolicy extracts the policy text from the raw program detail
// body. h1 carries the policy in the detail attributes rather than a
// dedicated endpoint; an absent or empty policy reads as nil.
func detailPolicy(body json.RawMessage) *string {
	var parsed struct {
		Attributes struct {
			Policy string `json:"policy"`
		} `json:"attributes"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil
	}
	if parsed.Attributes.Policy == "" {
		return nil
	}
	return &parsed.Attributes.Policy
}

func projectScopeAsset(item json.RawMessage) (ScopeAsset, error) {
	var parsed struct {
		Attributes struct {
			AssetIdentifier       *string `json:"asset_identifier"`
			AssetType             *string `json:"asset_type"`
			EligibleForBounty     bool    `json:"eligible_for_bounty"`
			EligibleForSubmission bool    `json:"eligible_for_submission"`
			MaxSeverity           *string `json:"max_severity"`
			Instruction           *string `json:"instruction"`
		} `json:"attributes"`
	}
	if err := json.Unmarshal(item, &parsed); err != nil {
		return ScopeAsset{}, fmt.Errorf("decoding scope asset: %w", err)
	}
	if parsed.Attributes.AssetIdentifier == nil || *parsed.Attributes.AssetIdentifier == "" {
		return ScopeAsset{}, fmt.Errorf("scope asset without asset_identifier in API response")
	}
	return ScopeAsset{
		Identifier:         *parsed.Attributes.AssetIdentifier,
		Type:               parsed.Attributes.AssetType,
		BountyEligible:     parsed.Attributes.EligibleForBounty,
		SubmissionEligible: parsed.Attributes.EligibleForSubmission,
		MaxSeverity:        parsed.Attributes.MaxSeverity,
		Instruction:        parsed.Attributes.Instruction,
	}, nil
}

// reportID tolerates the live hacktivity feed, where the item id is a
// JSON number, while other resources carry string ids.
type reportID string

func (id *reportID) UnmarshalJSON(raw []byte) error {
	var number json.Number
	if err := json.Unmarshal(raw, &number); err == nil {
		*id = reportID(number)
		return nil
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return fmt.Errorf("id is neither number nor string: %w", err)
	}
	*id = reportID(text)
	return nil
}

// projectReport reduces one raw hacktivity item to the common
// projection. The item shape is verified against the live API: the id
// is a number, the report link ships in attributes.url, and the fields
// are severity_rating and total_awarded_amount. A malformed item is an
// API contract break, not a skippable row: it fails the fetch loudly.
func projectReport(item json.RawMessage) (Report, error) {
	var parsed struct {
		ID         reportID `json:"id"`
		Attributes struct {
			Title              *string  `json:"title"`
			SeverityRating     *string  `json:"severity_rating"`
			TotalAwardedAmount *float64 `json:"total_awarded_amount"`
			DisclosedAt        *string  `json:"disclosed_at"`
			URL                *string  `json:"url"`
		} `json:"attributes"`
	}
	if err := json.Unmarshal(item, &parsed); err != nil {
		return Report{}, fmt.Errorf("decoding item: %w", err)
	}
	report := Report{
		Title:       parsed.Attributes.Title,
		Severity:    parsed.Attributes.SeverityRating,
		Awarded:     parsed.Attributes.TotalAwardedAmount,
		DisclosedAt: parsed.Attributes.DisclosedAt,
		URL:         reportLink(string(parsed.ID)),
	}
	if parsed.Attributes.URL != nil && *parsed.Attributes.URL != "" {
		report.URL = *parsed.Attributes.URL
	}
	return report, nil
}

func reportLink(reportID string) string {
	if reportID == "" {
		return ""
	}
	return reportBaseURL + reportID
}

func decodeJSON(body []byte, out any) error {
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("decoding: %w", err)
	}
	return nil
}

// sleepContext pauses for d unless the context ends first.
func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
