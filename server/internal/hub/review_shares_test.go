package hub

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

type memReviewStore struct {
	mu        sync.Mutex
	snapshots map[string]*db.ReviewSnapshot
	byHash    map[string]string
	assets    map[string]map[string]db.ReviewSnapshotAsset
	reviewers map[string]*db.ReviewReviewerIdentity
	byCookie  map[string]string
	unlocks   map[string]int
	comments  map[string][]db.ReviewComment
}

func newMemReviewStore() *memReviewStore {
	return &memReviewStore{
		snapshots: map[string]*db.ReviewSnapshot{},
		byHash:    map[string]string{},
		assets:    map[string]map[string]db.ReviewSnapshotAsset{},
		reviewers: map[string]*db.ReviewReviewerIdentity{},
		byCookie:  map[string]string{},
		unlocks:   map[string]int{},
		comments:  map[string][]db.ReviewComment{},
	}
}

func (m *memReviewStore) CreateReviewSnapshot(_ context.Context, snap db.ReviewSnapshot, assets []db.ReviewSnapshotAsset) (db.ReviewSnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	snap.CreatedAt = now
	snap.UpdatedAt = now
	snap.HasPasscode = snap.PasscodeHash != ""
	snap.AssetCount = len(assets)
	cp := snap
	m.snapshots[snap.ID] = &cp
	m.byHash[snap.TokenHash] = snap.ID
	m.assets[snap.ID] = map[string]db.ReviewSnapshotAsset{}
	for _, a := range assets {
		a.SnapshotID = snap.ID
		a.CreatedAt = now
		m.assets[snap.ID][a.ID] = a
	}
	return cp, nil
}

func (m *memReviewStore) ListReviewSnapshots(_ context.Context, sourceMachine, sourceSession string) ([]db.ReviewSnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []db.ReviewSnapshot
	for _, s := range m.snapshots {
		if sourceMachine != "" && s.SourceMachine != sourceMachine {
			continue
		}
		if sourceSession != "" && s.SourceSession != sourceSession {
			continue
		}
		cp := *s
		cp.CommentCount = len(m.comments[s.ID])
		cp.AssetCount = len(m.assets[s.ID])
		out = append(out, cp)
	}
	slices.SortFunc(out, func(a, b db.ReviewSnapshot) int {
		if !a.CreatedAt.Equal(b.CreatedAt) {
			if a.CreatedAt.After(b.CreatedAt) {
				return -1
			}
			return 1
		}
		return strings.Compare(b.ID, a.ID)
	})
	return out, nil
}

func (m *memReviewStore) ReviewSnapshotByID(_ context.Context, id string) (*db.ReviewSnapshot, []db.ReviewSnapshotAsset, []db.ReviewComment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.snapshots[id]
	if !ok {
		return nil, nil, nil, db.ErrReviewNotFound
	}
	cp := *s
	var assets []db.ReviewSnapshotAsset
	for _, a := range m.assets[id] {
		a.Data = nil
		assets = append(assets, a)
	}
	comments := append([]db.ReviewComment(nil), m.comments[id]...)
	cp.AssetCount = len(assets)
	cp.CommentCount = len(comments)
	return &cp, assets, comments, nil
}

func (m *memReviewStore) ReviewSnapshotByTokenHash(_ context.Context, tokenHash string) (*db.ReviewSnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, ok := m.byHash[tokenHash]
	if !ok {
		return nil, db.ErrReviewNotFound
	}
	cp := *m.snapshots[id]
	return &cp, nil
}

func (m *memReviewStore) UpdateReviewSnapshot(_ context.Context, id string, upd db.ReviewSnapshotUpdate) (*db.ReviewSnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.snapshots[id]
	if !ok {
		return nil, db.ErrReviewNotFound
	}
	if upd.Title != nil {
		s.Title = *upd.Title
	}
	if upd.Locked != nil {
		s.Locked = *upd.Locked
	}
	if upd.PasscodeHash != nil {
		s.PasscodeHash = *upd.PasscodeHash
		s.HasPasscode = s.PasscodeHash != ""
	}
	if upd.BumpPasscode {
		s.PasscodeVersion++
	}
	if upd.ClearExpiry {
		s.ExpiresAt = nil
	} else if upd.ExpiresAt != nil {
		t := *upd.ExpiresAt
		s.ExpiresAt = &t
	}
	s.UpdatedAt = time.Now().UTC()
	cp := *s
	cp.CommentCount = len(m.comments[id])
	cp.AssetCount = len(m.assets[id])
	return &cp, nil
}

func (m *memReviewStore) RevokeReviewSnapshot(_ context.Context, id string) (*db.ReviewSnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.snapshots[id]
	if !ok {
		return nil, db.ErrReviewNotFound
	}
	if s.RevokedAt == nil {
		now := time.Now().UTC()
		s.RevokedAt = &now
	}
	s.UpdatedAt = time.Now().UTC()
	cp := *s
	cp.CommentCount = len(m.comments[id])
	cp.AssetCount = len(m.assets[id])
	return &cp, nil
}

func (m *memReviewStore) ReviewSnapshotAssetsMeta(_ context.Context, snapshotID string) ([]db.ReviewSnapshotAsset, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []db.ReviewSnapshotAsset{}
	for _, a := range m.assets[snapshotID] {
		a.Data = nil
		out = append(out, a)
	}
	return out, nil
}

func (m *memReviewStore) ReviewSnapshotAsset(_ context.Context, snapshotID, assetID string) (*db.ReviewSnapshotAsset, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.assets[snapshotID][assetID]
	if !ok {
		return nil, db.ErrReviewNotFound
	}
	return &a, nil
}

func (m *memReviewStore) ReviewReviewerByCookieHash(_ context.Context, cookieHash string) (*db.ReviewReviewerIdentity, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, ok := m.byCookie[cookieHash]
	if !ok {
		return nil, nil
	}
	r := m.reviewers[id]
	r.LastSeenAt = time.Now().UTC()
	cp := *r
	return &cp, nil
}

func (m *memReviewStore) CreateReviewReviewer(_ context.Context, id, cookieHash string) (*db.ReviewReviewerIdentity, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	r := &db.ReviewReviewerIdentity{
		ID: id, CookieHash: cookieHash, CreatedAt: now, UpdatedAt: now, LastSeenAt: now,
	}
	m.reviewers[id] = r
	m.byCookie[cookieHash] = id
	cp := *r
	return &cp, nil
}

func (m *memReviewStore) UpdateReviewReviewerName(_ context.Context, snapshotID, reviewerID, displayName string) (*db.ReviewReviewerIdentity, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.reviewers[reviewerID]
	if !ok {
		return nil, errors.New("reviewer missing")
	}
	r.DisplayName = displayName
	r.UpdatedAt = time.Now().UTC()
	if snapshotID != "" {
		cs := m.comments[snapshotID]
		for i := range cs {
			if cs[i].ReviewerID == reviewerID {
				cs[i].AuthorName = displayName
			}
		}
	}
	cp := *r
	return &cp, nil
}

func (m *memReviewStore) IsReviewUnlocked(_ context.Context, snapshotID, reviewerID string, passcodeVersion int) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.unlocks[snapshotID+":"+reviewerID]
	return ok && v == passcodeVersion, nil
}

func (m *memReviewStore) RecordReviewUnlock(_ context.Context, snapshotID, reviewerID string, passcodeVersion int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.unlocks[snapshotID+":"+reviewerID] = passcodeVersion
	return nil
}

func (m *memReviewStore) ReviewComments(_ context.Context, snapshotID, viewerReviewerID string) ([]db.ReviewComment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]db.ReviewComment, 0, len(m.comments[snapshotID]))
	for _, c := range m.comments[snapshotID] {
		c.IsMine = viewerReviewerID != "" && c.ReviewerID == viewerReviewerID
		out = append(out, c)
	}
	return out, nil
}

func (m *memReviewStore) CreateReviewComment(_ context.Context, c db.ReviewComment) (db.ReviewComment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c.ParentID != nil && *c.ParentID != "" {
		found := false
		for _, existing := range m.comments[c.SnapshotID] {
			if existing.ID == *c.ParentID {
				found = true
				break
			}
		}
		if !found {
			return db.ReviewComment{}, db.ErrReviewCommentParent
		}
	}
	c.CreatedAt = time.Now().UTC()
	c.IsMine = true
	m.comments[c.SnapshotID] = append(m.comments[c.SnapshotID], c)
	return c, nil
}

type fakeReviewHubStore struct {
	Store
	*memReviewStore
}

func newTestReviewHub(t *testing.T) (*Hub, *memReviewStore, http.Handler) {
	t.Helper()
	dir := t.TempDir()
	reviewDir := filepath.Join(dir, "web", "public-review")
	if err := os.MkdirAll(filepath.Join(reviewDir, "review-assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(reviewDir, "index.html"), []byte("<!doctype html><html><body>review-app</body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(reviewDir, "review-assets", "app.js"), []byte("console.log('review');"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Put a distinct main web app index.html to assert /r/ never falls back to it.
	if err := os.WriteFile(filepath.Join(dir, "web", "index.html"), []byte("<!doctype html><html><body>main-app</body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	mem := newMemReviewStore()
	cfg := &Config{
		dir:       dir,
		PublicURL: "https://hub.example.test",
		Token:     "master-secret-token",
	}
	h := &Hub{
		cfg:    cfg,
		store:  &fakeReviewHubStore{memReviewStore: mem},
		logger: log.New(io.Discard, "", 0),
	}
	return h, mem, h.routes()
}

func assertReviewHeaders(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	if got := w.Header().Get("X-Robots-Tag"); got != "noindex, noarchive, nofollow" {
		t.Fatalf("X-Robots-Tag = %q", got)
	}
	if got := w.Header().Get("Referrer-Policy"); got != "no-referrer" {
		t.Fatalf("Referrer-Policy = %q", got)
	}
	if got := w.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}
	if got := w.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q", got)
	}
	if got := w.Header().Get("X-Frame-Options"); got != "DENY" {
		t.Fatalf("X-Frame-Options = %q", got)
	}
	if got := w.Header().Get("Cross-Origin-Resource-Policy"); got != "same-origin" {
		t.Fatalf("Cross-Origin-Resource-Policy = %q", got)
	}
	if got := w.Header().Get("Content-Security-Policy"); got == "" {
		t.Fatal("missing Content-Security-Policy")
	}
}

func TestReviewRedactionInLogsAndRoutes(t *testing.T) {
	tok := "abcdefghijklmnopqrstuvwxyz0123456789ABCD"
	for _, p := range []string{
		"/r/" + tok,
		"/api/public/reviews/" + tok,
		"/api/public/reviews/" + tok + "/comments",
		"/api/public/reviews/" + tok + "/assets/asset12345",
	} {
		if got := loggedPath(p); strings.Contains(got, tok) || strings.Contains(got, "asset12345") {
			t.Fatalf("loggedPath(%q) leaked secret/id: %q", p, got)
		}
		if got := routeOf(httptest.NewRequest(http.MethodGet, p, nil)); strings.Contains(got, tok) {
			t.Fatalf("routeOf(%q) leaked secret: %q", p, got)
		}
	}

	h, _, _ := newTestReviewHub(t)
	var logBuf bytes.Buffer
	h.logger = log.New(&logBuf, "", 0)
	panicking := recoverPanics(h, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("sensitive-panic-token-" + tok)
	}))
	w := httptest.NewRecorder()
	panicking.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/public/reviews/"+tok, nil))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("panic status = %d", w.Code)
	}
	assertReviewHeaders(t, w)
	if strings.Contains(w.Body.String(), tok) || strings.Contains(logBuf.String(), tok) {
		t.Fatal("panic response or log leaked token")
	}
}

func TestReviewLifecyclePasscodeLockRevokeAndIdentityIsolation(t *testing.T) {
	h, mem, handler := newTestReviewHub(t)

	// 1. Create requires confirmed: true
	unconfirmedBody := `{"title":"Arch","markdown":"# Hi","confirmed":false}`
	req := httptest.NewRequest(http.MethodPost, "https://hub.example.test/api/v1/review-shares", strings.NewReader(unconfirmedBody))
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("Authorization", "Bearer "+h.cfg.Token)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "confirmation_required") {
		t.Fatalf("expected confirmation_required, got %d %s", w.Code, w.Body.String())
	}

	// 2. SVG asset sanitization strips scripts/events/foreignObject/javascript URLs
	dirtySVG := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10" onload="alert(1)"><script>alert(2)</script><foreignObject><div>x</div></foreignObject><a href="javascript:alert(3)"><rect width="10" height="10"/></a><circle cx="5" cy="5" r="4" onclick="alert(4)"/></svg>`
	createPayload := map[string]any{
		"title":          "Design Spec",
		"markdown":       "# Overview\n\n![diagram](./arch.svg)",
		"source_machine": "mac",
		"source_session": "sess1",
		"passcode":       "secret-pass",
		"confirmed":      true,
		"assets": []map[string]any{
			{
				"original_ref": "./arch.svg",
				"filename":     "arch.svg",
				"mime_type":    "image/svg+xml",
				"data_base64":  base64.StdEncoding.EncodeToString([]byte(dirtySVG)),
			},
		},
	}
	cb, _ := json.Marshal(createPayload)
	req = httptest.NewRequest(http.MethodPost, "https://hub.example.test/api/v1/review-shares", bytes.NewReader(cb))
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("Authorization", "Bearer "+h.cfg.Token)
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create failed: %d %s", w.Code, w.Body.String())
	}
	var createResp struct {
		Review struct {
			ID          string `json:"id"`
			HasPasscode bool   `json:"has_passcode"`
			AssetCount  int    `json:"asset_count"`
		} `json:"review"`
		PublicURL string `json:"public_url"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &createResp); err != nil {
		t.Fatal(err)
	}
	if !createResp.Review.HasPasscode || createResp.Review.AssetCount != 1 {
		t.Fatalf("unexpected createResp: %+v", createResp)
	}
	rawToken := strings.TrimPrefix(createResp.PublicURL, "https://hub.example.test/r/")
	if len(rawToken) < 40 {
		t.Fatalf("token too short: %q", rawToken)
	}
	if _, stored := mem.snapshots[createResp.Review.ID]; !stored {
		t.Fatal("snapshot missing from store")
	}
	if mem.snapshots[createResp.Review.ID].TokenHash == rawToken {
		t.Fatal("raw token stored instead of hash")
	}

	// 3. /r/<token> works directly on Hub AND never falls back to main app on invalid /r paths
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "https://hub.example.test/r/"+rawToken, nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "review-app") {
		t.Fatalf("review page failed: %d %s", w.Code, w.Body.String())
	}
	assertReviewHeaders(t, w)

	for _, bad := range []string{"/r", "/r/", "/r/short", "/public-review/index.html"} {
		w = httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "https://hub.example.test"+bad, nil))
		if w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "main-app") {
			t.Fatalf("%s fell through or returned %d: %s", bad, w.Code, w.Body.String())
		}
		assertReviewHeaders(t, w)
	}

	// 4. First GET /api/public/reviews/<token> issues HttpOnly SameSite=Lax scoped cookie and enforces passcode gate
	w = httptest.NewRecorder()
	r1 := httptest.NewRequest(http.MethodGet, "https://hub.example.test/api/public/reviews/"+rawToken, nil)
	r1.RemoteAddr = "198.51.100.10:1234"
	handler.ServeHTTP(w, r1)
	if w.Code != http.StatusOK {
		t.Fatalf("public GET failed: %d %s", w.Code, w.Body.String())
	}
	assertReviewHeaders(t, w)
	if strings.Contains(w.Body.String(), "Design Spec") || strings.Contains(w.Body.String(), "# Overview") {
		t.Fatal("passcode-protected snapshot leaked title or markdown before unlock")
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != reviewCookieName || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteLaxMode || cookies[0].Path != publicReviewPrefix {
		t.Fatalf("unexpected cookie attributes: %+v", cookies)
	}
	reviewer1Cookie := cookies[0]

	// 5. Wrong passcode fails and eventually rate-limits; correct passcode unlocks
	for i := 0; i < 5; i++ {
		req := httptest.NewRequest(http.MethodPost, "https://hub.example.test/api/public/reviews/"+rawToken+"/unlock", strings.NewReader(`{"passcode":"wrong"}`))
		req.RemoteAddr = "198.51.100.10:1234"
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(reviewer1Cookie)
		w = httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("attempt %d: expected 403, got %d", i, w.Code)
		}
	}
	// 6th attempt from same IP hits rate limit
	req = httptest.NewRequest(http.MethodPost, "https://hub.example.test/api/public/reviews/"+rawToken+"/unlock", strings.NewReader(`{"passcode":"secret-pass"}`))
	req.RemoteAddr = "198.51.100.10:1234"
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(reviewer1Cookie)
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
		t.Fatalf("expected 429 rate_limited, got %d", w.Code)
	}

	// Reviewer 1 moves to a different Wi-Fi IP with same cookie -> unlocks cleanly & keeps identity
	req = httptest.NewRequest(http.MethodPost, "https://hub.example.test/api/public/reviews/"+rawToken+"/unlock", strings.NewReader(`{"passcode":"secret-pass"}`))
	req.RemoteAddr = "203.0.113.55:4444"
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(reviewer1Cookie)
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("unlock on new IP failed: %d %s", w.Code, w.Body.String())
	}

	// Fetch unlocked review + asset
	req = httptest.NewRequest(http.MethodGet, "https://hub.example.test/api/public/reviews/"+rawToken, nil)
	req.RemoteAddr = "203.0.113.55:4444"
	req.AddCookie(reviewer1Cookie)
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Design Spec") {
		t.Fatalf("unlocked GET failed: %d %s", w.Code, w.Body.String())
	}
	var pubGet struct {
		Review struct {
			Assets []struct {
				ID string `json:"id"`
			} `json:"assets"`
		} `json:"review"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &pubGet)
	assetID := pubGet.Review.Assets[0].ID

	// Asset endpoint rejects without unlocked cookie, serves sanitized SVG with unlocked cookie
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "https://hub.example.test/api/public/reviews/"+rawToken+"/assets/"+assetID, nil))
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for locked asset without cookie, got %d", w.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "https://hub.example.test/api/public/reviews/"+rawToken+"/assets/"+assetID, nil)
	req.AddCookie(reviewer1Cookie)
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/svg+xml" || w.Header().Get("Content-Security-Policy") != "sandbox" {
		t.Fatalf("asset fetch failed: %d ct=%q csp=%q", w.Code, w.Header().Get("Content-Type"), w.Header().Get("Content-Security-Policy"))
	}
	svgOut := w.Body.String()
	for _, bad := range []string{"<script", "<foreignObject", "onload", "onclick", "javascript:"} {
		if strings.Contains(strings.ToLower(svgOut), strings.ToLower(bad)) {
			t.Fatalf("sanitized SVG still contained %q: %s", bad, svgOut)
		}
	}

	// 6. Reviewer 1 comments, then Reviewer 2 behind same NAT IP unlocks and comments with distinct identity
	req = httptest.NewRequest(http.MethodPost, "https://hub.example.test/api/public/reviews/"+rawToken+"/comments", strings.NewReader(`{"section_key":"sec-1","body":"First thought","display_name":"Alice"}`))
	req.RemoteAddr = "203.0.113.55:4444"
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(reviewer1Cookie)
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("comment 1 failed: %d %s", w.Code, w.Body.String())
	}
	var c1Resp struct {
		Comment struct {
			ID     string `json:"id"`
			IsMine bool   `json:"is_mine"`
		} `json:"comment"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &c1Resp)

	// Reviewer 2 from exact same IP 203.0.113.55 without cookie
	req = httptest.NewRequest(http.MethodPost, "https://hub.example.test/api/public/reviews/"+rawToken+"/unlock", strings.NewReader(`{"passcode":"secret-pass"}`))
	req.RemoteAddr = "203.0.113.55:5555"
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("reviewer 2 unlock failed: %d", w.Code)
	}
	reviewer2Cookie := w.Result().Cookies()[0]
	if reviewer2Cookie.Value == reviewer1Cookie.Value {
		t.Fatal("same NAT IP merged two distinct reviewers")
	}

	replyBody, _ := json.Marshal(map[string]any{
		"section_key":  "sec-1",
		"parent_id":    c1Resp.Comment.ID,
		"body":         "Reply from Bob",
		"display_name": "Bob",
	})
	req = httptest.NewRequest(http.MethodPost, "https://hub.example.test/api/public/reviews/"+rawToken+"/comments", bytes.NewReader(replyBody))
	req.RemoteAddr = "203.0.113.55:5555"
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(reviewer2Cookie)
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("reply failed: %d %s", w.Code, w.Body.String())
	}

	// Reviewer 1 checks GET: sees Alice's comment as is_mine=true and Bob's reply as is_mine=false
	req = httptest.NewRequest(http.MethodGet, "https://hub.example.test/api/public/reviews/"+rawToken, nil)
	req.AddCookie(reviewer1Cookie)
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	var r1View struct {
		Comments []struct {
			AuthorName string `json:"author_name"`
			IsMine     bool   `json:"is_mine"`
		} `json:"comments"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &r1View)
	if len(r1View.Comments) != 2 || !r1View.Comments[0].IsMine || r1View.Comments[1].IsMine || r1View.Comments[1].AuthorName != "Bob" {
		t.Fatalf("unexpected identity isolation in comments: %+v", r1View.Comments)
	}

	// 7. Lock stops new comments while remaining readable
	req = httptest.NewRequest(http.MethodPatch, "https://hub.example.test/api/v1/review-shares/"+createResp.Review.ID, strings.NewReader(`{"locked":true}`))
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("Authorization", "Bearer "+h.cfg.Token)
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("lock patch failed: %d %s", w.Code, w.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "https://hub.example.test/api/public/reviews/"+rawToken+"/comments", strings.NewReader(`{"section_key":"sec-1","body":"Blocked"}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(reviewer1Cookie)
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusLocked {
		t.Fatalf("expected 423 locked, got %d", w.Code)
	}

	// 8. Revoke immediately blocks reading, assets, unlocking, and commenting
	req = httptest.NewRequest(http.MethodDelete, "https://hub.example.test/api/v1/review-shares/"+createResp.Review.ID, nil)
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("Authorization", "Bearer "+h.cfg.Token)
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("revoke failed: %d", w.Code)
	}
	for _, tc := range []struct {
		method, path string
	}{
		{http.MethodGet, "/api/public/reviews/" + rawToken},
		{http.MethodGet, "/api/public/reviews/" + rawToken + "/assets/" + assetID},
		{http.MethodPost, "/api/public/reviews/" + rawToken + "/unlock"},
		{http.MethodPost, "/api/public/reviews/" + rawToken + "/comments"},
	} {
		req := httptest.NewRequest(tc.method, "https://hub.example.test"+tc.path, strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(reviewer1Cookie)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusGone {
			t.Fatalf("%s %s after revoke = %d, want 410", tc.method, tc.path, w.Code)
		}
	}
}

func TestReviewExpirationSharingOriginAndAuthIsolation(t *testing.T) {
	h, mem, _ := newTestReviewHub(t)
	h.cfg.Sharing = &SharingConfig{PublicOrigin: "https://share.example.test"}
	handler := h.routes()

	// Create snapshot
	cb, _ := json.Marshal(map[string]any{
		"title":     "Expiry & Origin Test",
		"markdown":  "# Hello",
		"confirmed": true,
	})
	req := httptest.NewRequest(http.MethodPost, "https://hub.example.test/api/v1/review-shares", bytes.NewReader(cb))
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("Authorization", "Bearer "+h.cfg.Token)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create failed: %d %s", w.Code, w.Body.String())
	}
	var createResp struct {
		Review struct {
			ID string `json:"id"`
		} `json:"review"`
		PublicURL string `json:"public_url"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &createResp)
	rawToken := strings.TrimPrefix(createResp.PublicURL, "https://share.example.test/r/")
	if rawToken == createResp.PublicURL {
		t.Fatalf("expected sharingOrigin in public_url, got %q", createResp.PublicURL)
	}

	// Works on BOTH Hub origin and sharingOrigin
	for _, host := range []string{"https://hub.example.test", "https://share.example.test"} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, host+"/r/"+rawToken, nil))
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "review-app") {
			t.Fatalf("%s /r/ failed: %d", host, w.Code)
		}
		w = httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, host+"/api/public/reviews/"+rawToken, nil))
		var resp struct {
			Review struct {
				Title string `json:"title"`
			} `json:"review"`
		}
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &resp) != nil || resp.Review.Title != "Expiry & Origin Test" {
			t.Fatalf("%s /api/public/reviews/ failed: %d %s", host, w.Code, w.Body.String())
		}
	}

	// Non-full role cannot call owner endpoints
	ownerMux := http.NewServeMux()
	h.reviewOwnerRoutes(ownerMux)
	roReq := httptest.NewRequest(http.MethodGet, "https://hub.example.test/api/v1/review-shares", nil)
	roReq = roReq.WithContext(context.WithValue(roReq.Context(), principalKey{}, principal{ID: "dev1", Role: roleReadOnly}))
	roW := httptest.NewRecorder()
	ownerMux.ServeHTTP(roW, roReq)
	if roW.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for roleReadOnly, got %d", roW.Code)
	}

	// Force expiration and verify 410 expired
	past := time.Now().UTC().Add(-time.Minute)
	mem.mu.Lock()
	mem.snapshots[createResp.Review.ID].ExpiresAt = &past
	mem.mu.Unlock()

	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "https://hub.example.test/api/public/reviews/"+rawToken, nil))
	if w.Code != http.StatusGone || !strings.Contains(w.Body.String(), "expired") {
		t.Fatalf("expected 410 expired, got %d %s", w.Code, w.Body.String())
	}
}
