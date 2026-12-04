package hub

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/shareproof"
)

const (
	publicReviewPrefix   = "/api/public/reviews/"
	reviewPagePrefix     = "/r/"
	reviewAssetsPrefix   = "/review-assets/"
	reviewCookieName     = "persona_review_anon"
	reviewMaxBodyBytes   = 24 << 20
	reviewMaxMarkdown    = 4 << 20
	reviewMaxAssets      = 32
	reviewMaxAssetBytes  = 8 << 20
	reviewMaxTotalAssets = 16 << 20
	reviewMaxCommentLen  = 4000
	reviewMaxNameLen     = 40
	reviewMaxTitleLen    = 200
	reviewMaxPasscodeLen = 128
	reviewMinPasscodeLen = 4
	reviewCSP            = "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self'; font-src 'self'; object-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'; worker-src 'none'"
)

var (
	reviewTokenPattern      = regexp.MustCompile(`^[A-Za-z0-9_-]{22,128}$`)
	reviewAssetIDPattern    = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)
	reviewSectionKeyPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)
)

type reviewShareStore interface {
	CreateReviewSnapshot(ctx context.Context, snap db.ReviewSnapshot, assets []db.ReviewSnapshotAsset) (db.ReviewSnapshot, error)
	ListReviewSnapshots(ctx context.Context, sourceMachine, sourceSession string) ([]db.ReviewSnapshot, error)
	ReviewSnapshotByID(ctx context.Context, id string) (*db.ReviewSnapshot, []db.ReviewSnapshotAsset, []db.ReviewComment, error)
	ReviewSnapshotByTokenHash(ctx context.Context, tokenHash string) (*db.ReviewSnapshot, error)
	UpdateReviewSnapshot(ctx context.Context, id string, upd db.ReviewSnapshotUpdate) (*db.ReviewSnapshot, error)
	RevokeReviewSnapshot(ctx context.Context, id string) (*db.ReviewSnapshot, error)
	ReviewSnapshotAssetsMeta(ctx context.Context, snapshotID string) ([]db.ReviewSnapshotAsset, error)
	ReviewSnapshotAsset(ctx context.Context, snapshotID, assetID string) (*db.ReviewSnapshotAsset, error)
	ReviewReviewerByCookieHash(ctx context.Context, cookieHash string) (*db.ReviewReviewerIdentity, error)
	CreateReviewReviewer(ctx context.Context, id, cookieHash string) (*db.ReviewReviewerIdentity, error)
	UpdateReviewReviewerName(ctx context.Context, snapshotID, reviewerID, displayName string) (*db.ReviewReviewerIdentity, error)
	IsReviewUnlocked(ctx context.Context, snapshotID, reviewerID string, passcodeVersion int) (bool, error)
	RecordReviewUnlock(ctx context.Context, snapshotID, reviewerID string, passcodeVersion int) error
	ReviewComments(ctx context.Context, snapshotID, viewerReviewerID string) ([]db.ReviewComment, error)
	CreateReviewComment(ctx context.Context, c db.ReviewComment) (db.ReviewComment, error)
}

func (h *Hub) reviewStore() reviewShareStore {
	s, _ := h.store.(reviewShareStore)
	return s
}

type reviewBucket struct {
	credit   float64
	at, seen time.Time
}

type reviewLimiter struct {
	mu      sync.Mutex
	buckets map[string]reviewBucket
}

func (l *reviewLimiter) allow(key string, rate, burst float64, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.buckets == nil {
		l.buckets = map[string]reviewBucket{}
	}
	for k, b := range l.buckets {
		if now.Sub(b.seen) > 10*time.Minute {
			delete(l.buckets, k)
		}
	}
	b, ok := l.buckets[key]
	if !ok {
		if len(l.buckets) >= 4096 {
			oldest, at := "", now
			for k, v := range l.buckets {
				if !v.seen.After(at) {
					oldest, at = k, v.seen
				}
			}
			delete(l.buckets, oldest)
		}
		b = reviewBucket{credit: burst, at: now}
	}
	b.credit = min(burst, b.credit+now.Sub(b.at).Seconds()*rate)
	b.at, b.seen = now, now
	if b.credit < 1 {
		l.buckets[key] = b
		return false
	}
	b.credit--
	l.buckets[key] = b
	return true
}

type reviewRuntimeState struct {
	ingress     shareIngress
	unlockLimit reviewLimiter
	writeLimit  reviewLimiter
	saltOnce    sync.Once
	salt        string
}

func (h *Hub) reviewIPSalt() string {
	h.review.saltOnce.Do(func() {
		if id := h.hubID(); id != "" {
			h.review.salt = id
			return
		}
		var b [16]byte
		_, _ = rand.Read(b[:])
		h.review.salt = hex.EncodeToString(b[:])
	})
	return h.review.salt
}

func (h *Hub) reviewIPHash(r *http.Request, now time.Time) (sourceKey, ipHash string, authenticated bool) {
	peer, auth := h.sharingPeer(r, now)
	sourceKey = shareSourceKey(peer)
	sum := sha256.Sum256([]byte("persona-review-ip/v1:" + h.reviewIPSalt() + ":" + sourceKey))
	return sourceKey, hex.EncodeToString(sum[:]), auth
}

func reviewHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Robots-Tag", "noindex, noarchive, nofollow")
	w.Header().Set("Content-Security-Policy", reviewCSP)
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set("X-Frame-Options", "DENY")
}

func reviewJSONError(w http.ResponseWriter, status int, code, msg string) {
	reviewHeaders(w)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"code": code, "error": msg})
}

func reviewNotFound(w http.ResponseWriter) {
	reviewJSONError(w, http.StatusNotFound, "not_found", "Review snapshot not found")
}

func isReviewPath(p string) bool {
	return p == "/r" || strings.HasPrefix(p, reviewPagePrefix) ||
		strings.HasPrefix(p, reviewAssetsPrefix) ||
		strings.HasPrefix(p, "/public-review/") ||
		strings.HasPrefix(p, publicReviewPrefix)
}

func exactReviewPageToken(p, rawPath string) (string, bool) {
	if rawPath != "" {
		return "", false
	}
	rest, ok := strings.CutPrefix(p, reviewPagePrefix)
	if !ok || !reviewTokenPattern.MatchString(rest) {
		return "", false
	}
	return rest, true
}

func redactReviewPath(p string) string {
	if strings.HasPrefix(p, reviewPagePrefix) {
		return reviewPagePrefix + "<capability>"
	}
	if rest, ok := strings.CutPrefix(p, publicReviewPrefix); ok {
		tok, tail, hasTail := strings.Cut(rest, "/")
		if tok == "" {
			return publicReviewPrefix
		}
		if hasTail {
			if strings.HasPrefix(tail, "assets/") {
				return publicReviewPrefix + "<capability>/assets/<asset>"
			}
			return publicReviewPrefix + "<capability>/" + tail
		}
		return publicReviewPrefix + "<capability>"
	}
	return p
}

func newReviewCapabilityToken() (raw, hash, preview string, err error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", "", "", err
	}
	raw = base64.RawURLEncoding.EncodeToString(b[:])
	sum := sha256.Sum256([]byte(raw))
	hash = hex.EncodeToString(sum[:])
	preview = raw[:4] + "…" + raw[len(raw)-4:]
	return raw, hash, preview, nil
}

func reviewTokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func reviewID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func reviewSnapshotStatus(s db.ReviewSnapshot, now time.Time) string {
	if s.RevokedAt != nil {
		return "revoked"
	}
	if s.ExpiresAt != nil && !now.Before(*s.ExpiresAt) {
		return "expired"
	}
	if s.Locked {
		return "locked"
	}
	return "active"
}

func (h *Hub) reviewPublicURL(rawToken string) string {
	if origin := h.sharingOrigin(); origin != "" {
		return origin + reviewPagePrefix + rawToken
	}
	if h.cfg != nil && strings.TrimSpace(h.cfg.PublicURL) != "" {
		return strings.TrimRight(strings.TrimSpace(h.cfg.PublicURL), "/") + reviewPagePrefix + rawToken
	}
	return reviewPagePrefix + rawToken
}

func (h *Hub) reviewPageRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/r", func(w http.ResponseWriter, r *http.Request) {
		reviewHeaders(w)
		http.NotFound(w, r)
	})
	mux.HandleFunc("/r/", h.serveReviewSite)
	mux.HandleFunc("/review-assets/", h.serveReviewSite)
	mux.HandleFunc("/public-review/", func(w http.ResponseWriter, r *http.Request) {
		reviewHeaders(w)
		http.NotFound(w, r)
	})
}

func (h *Hub) serveReviewSite(w http.ResponseWriter, r *http.Request) {
	reviewHeaders(w)
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		reviewNotFound(w)
		return
	}
	name := ""
	if _, ok := exactReviewPageToken(r.URL.Path, r.URL.RawPath); ok {
		name = "index.html"
	} else if strings.HasPrefix(r.URL.Path, reviewAssetsPrefix) && r.URL.RawPath == "" && path.Clean(r.URL.Path) == r.URL.Path {
		name = strings.TrimPrefix(r.URL.Path, "/")
	}
	if name == "" || strings.Contains(name, "..") {
		reviewNotFound(w)
		return
	}
	var site fs.FS
	if h.cfg != nil && h.cfg.dir != "" {
		dir := filepath.Join(h.cfg.dir, "web", "public-review")
		if st, err := os.Stat(filepath.Join(dir, "index.html")); err == nil && st.Mode().IsRegular() {
			site = os.DirFS(dir)
		}
	}
	if site == nil {
		embedded, err := fs.Sub(webDist, "webdist/public-review")
		if err == nil {
			if st, err := fs.Stat(embedded, "index.html"); err == nil && st.Mode().IsRegular() {
				site = embedded
			}
		}
	}
	if site == nil {
		reviewNotFound(w)
		return
	}
	f, err := site.Open(name)
	if err != nil {
		reviewNotFound(w)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > 2<<20 {
		reviewNotFound(w)
		return
	}
	b, err := io.ReadAll(io.LimitReader(f, (2<<20)+1))
	if err != nil || len(b) > 2<<20 {
		reviewNotFound(w)
		return
	}
	if ct := mime.TypeByExtension(path.Ext(name)); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	if r.Method == http.MethodGet {
		_, _ = w.Write(b)
	}
}

func (h *Hub) reviewOwnerRoutes(api *http.ServeMux) {
	wrap := func(fn func(http.ResponseWriter, *http.Request, reviewShareStore, principal)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			p := principalOf(r.Context())
			if p.Role != roleFull || p.PairHash != "" || p.Extension != "" {
				writeErrCode(w, http.StatusForbidden, "permission_denied", errors.New("full owner credentials required"))
				return
			}
			store := h.reviewStore()
			if store == nil {
				writeErrCode(w, http.StatusServiceUnavailable, "unavailable", errors.New("review store unavailable"))
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
			defer cancel()
			fn(w, r.WithContext(ctx), store, p)
		}
	}

	api.HandleFunc("POST /api/v1/review-shares", wrap(h.createReviewShare))
	api.HandleFunc("GET /api/v1/review-shares", wrap(h.listReviewShares))
	api.HandleFunc("GET /api/v1/review-shares/{id}", wrap(h.getReviewShare))
	api.HandleFunc("PATCH /api/v1/review-shares/{id}", wrap(h.patchReviewShare))
	api.HandleFunc("DELETE /api/v1/review-shares/{id}", wrap(h.revokeReviewShare))
}

type createReviewAssetInput struct {
	OriginalRef string `json:"original_ref"`
	Filename    string `json:"filename"`
	MimeType    string `json:"mime_type"`
	DataBase64  string `json:"data_base64"`
}

type createReviewShareRequest struct {
	Title          string                   `json:"title"`
	Markdown       string                   `json:"markdown"`
	SourceMachine  string                   `json:"source_machine"`
	SourceSession  string                   `json:"source_session"`
	SourceItemID   string                   `json:"source_item_id"`
	Passcode       string                   `json:"passcode"`
	ExpiresInHours *int                     `json:"expires_in_hours"`
	ExpiresAt      *time.Time               `json:"expires_at"`
	Confirmed      bool                     `json:"confirmed"`
	Assets         []createReviewAssetInput `json:"assets"`
}

func (h *Hub) createReviewShare(w http.ResponseWriter, r *http.Request, store reviewShareStore, p principal) {
	var req createReviewShareRequest
	if err := decodeJSONBody(w, r, &req, reviewMaxBodyBytes); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_request", err)
		return
	}
	if !req.Confirmed {
		writeErrCode(w, http.StatusBadRequest, "confirmation_required", errors.New("explicit confirmation is required before publishing"))
		return
	}
	title := strings.TrimSpace(req.Title)
	if title == "" || utf8.RuneCountInString(title) > reviewMaxTitleLen {
		writeErrCode(w, http.StatusBadRequest, "invalid_title", errors.New("title must be 1..200 characters"))
		return
	}
	if strings.TrimSpace(req.Markdown) == "" || len(req.Markdown) > reviewMaxMarkdown || !utf8.ValidString(req.Markdown) {
		writeErrCode(w, http.StatusBadRequest, "invalid_markdown", errors.New("markdown must be valid UTF-8 up to 4 MiB"))
		return
	}
	if len(req.Assets) > reviewMaxAssets {
		writeErrCode(w, http.StatusBadRequest, "asset_limit", errors.New("too many assets"))
		return
	}
	var passcodeHash string
	passcodeVersion := 0
	if req.Passcode != "" {
		if err := validateReviewPasscode(req.Passcode); err != nil {
			writeErrCode(w, http.StatusBadRequest, "invalid_passcode", err)
			return
		}
		var err error
		passcodeHash, err = hashAdminPassword(req.Passcode)
		if err != nil {
			writeErrCode(w, http.StatusInternalServerError, "internal", errors.New("failed to hash passcode"))
			return
		}
		passcodeVersion = 1
	}
	var expiresAt *time.Time
	now := time.Now().UTC()
	if req.ExpiresAt != nil {
		t := req.ExpiresAt.UTC()
		if !t.After(now) || t.After(now.Add(365*24*time.Hour)) {
			writeErrCode(w, http.StatusBadRequest, "invalid_expiry", errors.New("expiry must be between now and 365 days"))
			return
		}
		expiresAt = &t
	} else if req.ExpiresInHours != nil && *req.ExpiresInHours != 0 {
		if *req.ExpiresInHours < 1 || *req.ExpiresInHours > 365*24 {
			writeErrCode(w, http.StatusBadRequest, "invalid_expiry", errors.New("expires_in_hours must be between 1 and 8760"))
			return
		}
		t := now.Add(time.Duration(*req.ExpiresInHours) * time.Hour)
		expiresAt = &t
	}

	assets := make([]db.ReviewSnapshotAsset, 0, len(req.Assets))
	totalAssetBytes := 0
	for _, in := range req.Assets {
		ref := strings.TrimSpace(in.OriginalRef)
		if ref == "" || len(ref) > 1024 {
			writeErrCode(w, http.StatusBadRequest, "invalid_asset", errors.New("asset original_ref is required"))
			return
		}
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(in.DataBase64))
		if err != nil {
			writeErrCode(w, http.StatusBadRequest, "invalid_asset", errors.New("invalid base64 asset data"))
			return
		}
		if len(decoded) == 0 || len(decoded) > reviewMaxAssetBytes {
			writeErrCode(w, http.StatusBadRequest, "invalid_asset", errors.New("asset size out of bounds"))
			return
		}
		mimeType, cleanData, err := validateAndSanitizeReviewAsset(in.MimeType, decoded)
		if err != nil {
			writeErrCode(w, http.StatusBadRequest, "invalid_asset", err)
			return
		}
		totalAssetBytes += len(cleanData)
		if totalAssetBytes > reviewMaxTotalAssets {
			writeErrCode(w, http.StatusBadRequest, "asset_limit", errors.New("total asset size exceeds 16 MiB"))
			return
		}
		aid, err := reviewID()
		if err != nil {
			writeErrCode(w, http.StatusInternalServerError, "internal", err)
			return
		}
		sum := sha256.Sum256(cleanData)
		assets = append(assets, db.ReviewSnapshotAsset{
			ID:          aid,
			OriginalRef: ref,
			Filename:    sanitizeAssetFilename(in.Filename, ref),
			MimeType:    mimeType,
			SizeBytes:   len(cleanData),
			SHA256:      hex.EncodeToString(sum[:]),
			Data:        cleanData,
		})
	}

	snapID, err := reviewID()
	if err != nil {
		writeErrCode(w, http.StatusInternalServerError, "internal", err)
		return
	}
	rawTok, tokHash, tokPreview, err := newReviewCapabilityToken()
	if err != nil {
		writeErrCode(w, http.StatusInternalServerError, "internal", err)
		return
	}
	ownerCred := p.ID
	if ownerCred == "" {
		ownerCred = "master"
	}
	created, err := store.CreateReviewSnapshot(r.Context(), db.ReviewSnapshot{
		ID:                snapID,
		TokenHash:         tokHash,
		TokenPreview:      tokPreview,
		Title:             title,
		Markdown:          req.Markdown,
		SourceMachine:     strings.TrimSpace(req.SourceMachine),
		SourceSession:     strings.TrimSpace(req.SourceSession),
		SourceItemID:      strings.TrimSpace(req.SourceItemID),
		OwnerCredentialID: ownerCred,
		PasscodeHash:      passcodeHash,
		PasscodeVersion:   passcodeVersion,
		Locked:            false,
		ExpiresAt:         expiresAt,
	}, assets)
	if err != nil {
		writeErrCode(w, http.StatusInternalServerError, "internal", errors.New("failed to save review snapshot"))
		return
	}
	w.WriteHeader(http.StatusCreated)
	writeJSON(w, map[string]any{
		"review":     reviewOwnerSummary(created, now),
		"public_url": h.reviewPublicURL(rawTok),
	})
}

func reviewOwnerSummary(s db.ReviewSnapshot, now time.Time) map[string]any {
	return map[string]any{
		"id":             s.ID,
		"token_preview":  s.TokenPreview,
		"title":          s.Title,
		"source_machine": s.SourceMachine,
		"source_session": s.SourceSession,
		"source_item_id": s.SourceItemID,
		"has_passcode":   s.HasPasscode,
		"locked":         s.Locked,
		"status":         reviewSnapshotStatus(s, now),
		"expires_at":     s.ExpiresAt,
		"revoked_at":     s.RevokedAt,
		"created_at":     s.CreatedAt,
		"updated_at":     s.UpdatedAt,
		"comment_count":  s.CommentCount,
		"asset_count":    s.AssetCount,
	}
}

func (h *Hub) listReviewShares(w http.ResponseWriter, r *http.Request, store reviewShareStore, _ principal) {
	q := r.URL.Query()
	list, err := store.ListReviewSnapshots(r.Context(), strings.TrimSpace(q.Get("source_machine")), strings.TrimSpace(q.Get("source_session")))
	if err != nil {
		writeErrCode(w, http.StatusInternalServerError, "internal", errors.New("failed to list review snapshots"))
		return
	}
	now := time.Now().UTC()
	out := make([]map[string]any, 0, len(list))
	for _, s := range list {
		out = append(out, reviewOwnerSummary(s, now))
	}
	writeJSON(w, map[string]any{"reviews": out})
}

func (h *Hub) getReviewShare(w http.ResponseWriter, r *http.Request, store reviewShareStore, _ principal) {
	id := r.PathValue("id")
	snap, assets, comments, err := store.ReviewSnapshotByID(r.Context(), id)
	if errors.Is(err, db.ErrReviewNotFound) {
		writeErrCode(w, http.StatusNotFound, "not_found", errors.New("review snapshot not found"))
		return
	}
	if err != nil {
		writeErrCode(w, http.StatusInternalServerError, "internal", errors.New("failed to load review snapshot"))
		return
	}
	now := time.Now().UTC()
	detail := reviewOwnerSummary(*snap, now)
	detail["markdown"] = snap.Markdown
	writeJSON(w, map[string]any{
		"review":   detail,
		"assets":   assets,
		"comments": comments,
	})
}

type patchReviewShareRequest struct {
	Title          *string    `json:"title"`
	Locked         *bool      `json:"locked"`
	Passcode       *string    `json:"passcode"`
	ClearPasscode  bool       `json:"clear_passcode"`
	ExpiresInHours *int       `json:"expires_in_hours"`
	ExpiresAt      *time.Time `json:"expires_at"`
	ClearExpiry    bool       `json:"clear_expiry"`
}

func (h *Hub) patchReviewShare(w http.ResponseWriter, r *http.Request, store reviewShareStore, _ principal) {
	id := r.PathValue("id")
	var req patchReviewShareRequest
	if err := decodeJSONBody(w, r, &req, 32<<10); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_request", err)
		return
	}
	var upd db.ReviewSnapshotUpdate
	if req.Title != nil {
		t := strings.TrimSpace(*req.Title)
		if t == "" || utf8.RuneCountInString(t) > reviewMaxTitleLen {
			writeErrCode(w, http.StatusBadRequest, "invalid_title", errors.New("title must be 1..200 characters"))
			return
		}
		upd.Title = &t
	}
	upd.Locked = req.Locked
	if req.ClearPasscode {
		empty := ""
		upd.PasscodeHash = &empty
		upd.BumpPasscode = true
	} else if req.Passcode != nil && *req.Passcode != "" {
		if err := validateReviewPasscode(*req.Passcode); err != nil {
			writeErrCode(w, http.StatusBadRequest, "invalid_passcode", err)
			return
		}
		hVal, err := hashAdminPassword(*req.Passcode)
		if err != nil {
			writeErrCode(w, http.StatusInternalServerError, "internal", errors.New("failed to hash passcode"))
			return
		}
		upd.PasscodeHash = &hVal
		upd.BumpPasscode = true
	}
	now := time.Now().UTC()
	if req.ClearExpiry {
		upd.ClearExpiry = true
	} else if req.ExpiresAt != nil {
		t := req.ExpiresAt.UTC()
		if !t.After(now) || t.After(now.Add(365*24*time.Hour)) {
			writeErrCode(w, http.StatusBadRequest, "invalid_expiry", errors.New("expiry must be between now and 365 days"))
			return
		}
		upd.ExpiresAt = &t
	} else if req.ExpiresInHours != nil {
		if *req.ExpiresInHours < 1 || *req.ExpiresInHours > 365*24 {
			writeErrCode(w, http.StatusBadRequest, "invalid_expiry", errors.New("expires_in_hours must be between 1 and 8760"))
			return
		}
		t := now.Add(time.Duration(*req.ExpiresInHours) * time.Hour)
		upd.ExpiresAt = &t
	}

	updated, err := store.UpdateReviewSnapshot(r.Context(), id, upd)
	if errors.Is(err, db.ErrReviewNotFound) {
		writeErrCode(w, http.StatusNotFound, "not_found", errors.New("review snapshot not found"))
		return
	}
	if err != nil {
		writeErrCode(w, http.StatusInternalServerError, "internal", errors.New("failed to update review snapshot"))
		return
	}
	writeJSON(w, map[string]any{"review": reviewOwnerSummary(*updated, now)})
}

func (h *Hub) revokeReviewShare(w http.ResponseWriter, r *http.Request, store reviewShareStore, _ principal) {
	id := r.PathValue("id")
	revoked, err := store.RevokeReviewSnapshot(r.Context(), id)
	if errors.Is(err, db.ErrReviewNotFound) {
		writeErrCode(w, http.StatusNotFound, "not_found", errors.New("review snapshot not found"))
		return
	}
	if err != nil {
		writeErrCode(w, http.StatusInternalServerError, "internal", errors.New("failed to revoke review snapshot"))
		return
	}
	writeJSON(w, map[string]any{"review": reviewOwnerSummary(*revoked, time.Now().UTC())})
}

func (h *Hub) handlePublicReviewAPI(w http.ResponseWriter, r *http.Request) {
	reviewHeaders(w)
	if r.URL.RawPath != "" {
		reviewNotFound(w)
		return
	}
	rest, ok := strings.CutPrefix(r.URL.Path, publicReviewPrefix)
	if !ok || rest == "" {
		reviewNotFound(w)
		return
	}
	token, tail, hasTail := strings.Cut(rest, "/")
	wellFormed := reviewTokenPattern.MatchString(token)
	tokenHash := ""
	if wellFormed {
		tokenHash = reviewTokenHash(token)
	}
	now := time.Now().UTC()
	sourceKey, ipHash, authenticated := h.reviewIPHash(r, now)
	if authenticated {
		w.Header().Set(shareproof.Acknowledgement, shareproof.Accepted)
	}
	release, admitted := h.review.ingress.enter(sourceKey, tokenHash, now)
	if !admitted {
		w.Header().Set("Retry-After", "15")
		reviewJSONError(w, http.StatusTooManyRequests, "rate_limited", "Too many requests; please retry shortly")
		return
	}
	defer release()

	if !wellFormed {
		reviewNotFound(w)
		return
	}
	store := h.reviewStore()
	if store == nil {
		reviewJSONError(w, http.StatusServiceUnavailable, "unavailable", "Review service is temporarily unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	r = r.WithContext(ctx)

	snap, err := store.ReviewSnapshotByTokenHash(ctx, tokenHash)
	if errors.Is(err, db.ErrReviewNotFound) {
		reviewNotFound(w)
		return
	}
	if err != nil {
		reviewJSONError(w, http.StatusServiceUnavailable, "unavailable", "Review service is temporarily unavailable")
		return
	}
	if snap.RevokedAt != nil {
		reviewJSONError(w, http.StatusGone, "revoked", "This review link has been revoked")
		return
	}
	if snap.ExpiresAt != nil && !now.Before(*snap.ExpiresAt) {
		reviewJSONError(w, http.StatusGone, "expired", "This review link has expired")
		return
	}

	if !hasTail {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			reviewNotFound(w)
			return
		}
		h.publicReviewGet(w, r, store, snap, now)
		return
	}
	if assetID, ok := strings.CutPrefix(tail, "assets/"); ok && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
		if !reviewAssetIDPattern.MatchString(assetID) {
			reviewNotFound(w)
			return
		}
		h.publicReviewAsset(w, r, store, snap, assetID)
		return
	}
	switch {
	case tail == "unlock" && r.Method == http.MethodPost:
		h.publicReviewUnlock(w, r, store, snap, ipHash, now)
	case tail == "profile" && r.Method == http.MethodPost:
		h.publicReviewProfile(w, r, store, snap)
	case tail == "comments" && r.Method == http.MethodPost:
		h.publicReviewCreateComment(w, r, store, snap, ipHash, now)
	default:
		reviewNotFound(w)
	}
}

func (h *Hub) ensureReviewerIdentity(w http.ResponseWriter, r *http.Request, store reviewShareStore) (*db.ReviewReviewerIdentity, error) {
	if c, err := r.Cookie(reviewCookieName); err == nil && reviewTokenPattern.MatchString(c.Value) {
		sum := sha256.Sum256([]byte(c.Value))
		if existing, err := store.ReviewReviewerByCookieHash(r.Context(), hex.EncodeToString(sum[:])); err != nil {
			return nil, err
		} else if existing != nil {
			return existing, nil
		}
	}
	var rawBytes [32]byte
	if _, err := rand.Read(rawBytes[:]); err != nil {
		return nil, err
	}
	rawCookie := base64.RawURLEncoding.EncodeToString(rawBytes[:])
	sum := sha256.Sum256([]byte(rawCookie))
	cookieHash := hex.EncodeToString(sum[:])
	id, err := reviewID()
	if err != nil {
		return nil, err
	}
	reviewer, err := store.CreateReviewReviewer(r.Context(), id, cookieHash)
	if err != nil {
		return nil, err
	}
	secure := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	http.SetCookie(w, &http.Cookie{
		Name:     reviewCookieName,
		Value:    rawCookie,
		Path:     publicReviewPrefix,
		MaxAge:   90 * 24 * 3600,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
	return reviewer, nil
}

func (h *Hub) existingReviewerIdentity(r *http.Request, store reviewShareStore) (*db.ReviewReviewerIdentity, error) {
	c, err := r.Cookie(reviewCookieName)
	if err != nil || !reviewTokenPattern.MatchString(c.Value) {
		return nil, nil
	}
	sum := sha256.Sum256([]byte(c.Value))
	return store.ReviewReviewerByCookieHash(r.Context(), hex.EncodeToString(sum[:]))
}

func (h *Hub) publicReviewGet(w http.ResponseWriter, r *http.Request, store reviewShareStore, snap *db.ReviewSnapshot, now time.Time) {
	reviewer, err := h.ensureReviewerIdentity(w, r, store)
	if err != nil {
		reviewJSONError(w, http.StatusServiceUnavailable, "unavailable", "Failed to initialize reviewer session")
		return
	}
	unlocked := !snap.HasPasscode
	if snap.HasPasscode {
		unlocked, err = store.IsReviewUnlocked(r.Context(), snap.ID, reviewer.ID, snap.PasscodeVersion)
		if err != nil {
			reviewJSONError(w, http.StatusServiceUnavailable, "unavailable", "Failed to check review unlock status")
			return
		}
	}
	viewer := map[string]any{
		"display_name": reviewer.DisplayName,
		"has_name":     reviewer.DisplayName != "",
	}
	w.Header().Set("Content-Type", "application/json")
	if !unlocked {
		if r.Method == http.MethodHead {
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":            "passcode_required",
			"requires_passcode": true,
			"unlocked":          false,
			"viewer":            viewer,
		})
		return
	}
	assets, err := store.ReviewSnapshotAssetsMeta(r.Context(), snap.ID)
	if err != nil {
		reviewJSONError(w, http.StatusServiceUnavailable, "unavailable", "Failed to load review assets")
		return
	}
	comments, err := store.ReviewComments(r.Context(), snap.ID, reviewer.ID)
	if err != nil {
		reviewJSONError(w, http.StatusServiceUnavailable, "unavailable", "Failed to load review comments")
		return
	}
	if r.Method == http.MethodHead {
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status":            reviewSnapshotStatus(*snap, now),
		"requires_passcode": snap.HasPasscode,
		"unlocked":          true,
		"locked":            snap.Locked,
		"review": map[string]any{
			"id":         snap.ID,
			"title":      snap.Title,
			"markdown":   snap.Markdown,
			"locked":     snap.Locked,
			"expires_at": snap.ExpiresAt,
			"created_at": snap.CreatedAt,
			"assets":     assets,
		},
		"comments": comments,
		"viewer":   viewer,
	})
}

func (h *Hub) publicReviewAsset(w http.ResponseWriter, r *http.Request, store reviewShareStore, snap *db.ReviewSnapshot, assetID string) {
	if snap.HasPasscode {
		reviewer, err := h.existingReviewerIdentity(r, store)
		if err != nil {
			reviewJSONError(w, http.StatusServiceUnavailable, "unavailable", "Failed to verify reviewer session")
			return
		}
		if reviewer == nil {
			reviewJSONError(w, http.StatusForbidden, "passcode_required", "Passcode unlock required")
			return
		}
		unlocked, err := store.IsReviewUnlocked(r.Context(), snap.ID, reviewer.ID, snap.PasscodeVersion)
		if err != nil {
			reviewJSONError(w, http.StatusServiceUnavailable, "unavailable", "Failed to verify review unlock")
			return
		}
		if !unlocked {
			reviewJSONError(w, http.StatusForbidden, "passcode_required", "Passcode unlock required")
			return
		}
	}
	asset, err := store.ReviewSnapshotAsset(r.Context(), snap.ID, assetID)
	if errors.Is(err, db.ErrReviewNotFound) {
		reviewNotFound(w)
		return
	}
	if err != nil {
		reviewJSONError(w, http.StatusServiceUnavailable, "unavailable", "Failed to load review asset")
		return
	}
	data := asset.Data
	if asset.MimeType == "image/svg+xml" {
		cleaned, err := sanitizeSVGBytes(asset.Data)
		if err != nil {
			reviewNotFound(w)
			return
		}
		data = cleaned
	}
	reviewHeaders(w)
	// Isolate standalone asset tabs via sandbox CSP while still allowing <img> rendering.
	w.Header().Set("Content-Security-Policy", "sandbox")
	w.Header().Set("Content-Type", asset.MimeType)
	w.Header().Set("Content-Disposition", contentDisposition("inline", asset.Filename))
	if r.Method == http.MethodGet {
		_, _ = w.Write(data)
	}
}

func decodePublicJSON(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) bool {
	if !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
		reviewJSONError(w, http.StatusBadRequest, "invalid_request", "JSON content-type required")
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		reviewJSONError(w, http.StatusBadRequest, "invalid_request", "Invalid request JSON")
		return false
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		reviewJSONError(w, http.StatusBadRequest, "invalid_request", "Invalid request JSON")
		return false
	}
	return true
}

func (h *Hub) publicReviewUnlock(w http.ResponseWriter, r *http.Request, store reviewShareStore, snap *db.ReviewSnapshot, ipHash string, now time.Time) {
	reviewer, err := h.ensureReviewerIdentity(w, r, store)
	if err != nil {
		reviewJSONError(w, http.StatusServiceUnavailable, "unavailable", "Failed to initialize reviewer session")
		return
	}
	var req struct {
		Passcode string `json:"passcode"`
	}
	if !decodePublicJSON(w, r, &req, 4<<10) {
		return
	}
	if !snap.HasPasscode {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"unlocked": true})
		return
	}
	// Strict brute-force limit per (ip_hash, snapshot_id) and per ip_hash.
	if !h.review.unlockLimit.allow("unlock:"+ipHash+":"+snap.ID, 1.0/30.0, 5, now) ||
		!h.review.unlockLimit.allow("unlock-ip:"+ipHash, 1.0/10.0, 15, now) {
		w.Header().Set("Retry-After", "30")
		reviewJSONError(w, http.StatusTooManyRequests, "rate_limited", "Too many unlock attempts; please wait before retrying")
		return
	}
	if !checkAdminPassword(snap.PasscodeHash, req.Passcode) {
		reviewJSONError(w, http.StatusForbidden, "invalid_passcode", "Incorrect passcode")
		return
	}
	if err := store.RecordReviewUnlock(r.Context(), snap.ID, reviewer.ID, snap.PasscodeVersion); err != nil {
		reviewJSONError(w, http.StatusServiceUnavailable, "unavailable", "Failed to save unlock state")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"unlocked": true})
}

func (h *Hub) publicReviewProfile(w http.ResponseWriter, r *http.Request, store reviewShareStore, snap *db.ReviewSnapshot) {
	reviewer, err := h.ensureReviewerIdentity(w, r, store)
	if err != nil {
		reviewJSONError(w, http.StatusServiceUnavailable, "unavailable", "Failed to initialize reviewer session")
		return
	}
	if snap.HasPasscode {
		unlocked, err := store.IsReviewUnlocked(r.Context(), snap.ID, reviewer.ID, snap.PasscodeVersion)
		if err != nil {
			reviewJSONError(w, http.StatusServiceUnavailable, "unavailable", "Failed to verify review unlock")
			return
		}
		if !unlocked {
			reviewJSONError(w, http.StatusForbidden, "passcode_required", "Passcode unlock required")
			return
		}
	}
	var req struct {
		DisplayName string `json:"display_name"`
	}
	if !decodePublicJSON(w, r, &req, 4<<10) {
		return
	}
	name, err := validateDisplayName(req.DisplayName)
	if err != nil {
		reviewJSONError(w, http.StatusBadRequest, "invalid_display_name", err.Error())
		return
	}
	updated, err := store.UpdateReviewReviewerName(r.Context(), snap.ID, reviewer.ID, name)
	if err != nil {
		reviewJSONError(w, http.StatusServiceUnavailable, "unavailable", "Failed to update display name")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"viewer": map[string]any{
			"display_name": updated.DisplayName,
			"has_name":     updated.DisplayName != "",
		},
	})
}

func (h *Hub) publicReviewCreateComment(w http.ResponseWriter, r *http.Request, store reviewShareStore, snap *db.ReviewSnapshot, ipHash string, now time.Time) {
	reviewer, err := h.ensureReviewerIdentity(w, r, store)
	if err != nil {
		reviewJSONError(w, http.StatusServiceUnavailable, "unavailable", "Failed to initialize reviewer session")
		return
	}
	if snap.HasPasscode {
		unlocked, err := store.IsReviewUnlocked(r.Context(), snap.ID, reviewer.ID, snap.PasscodeVersion)
		if err != nil {
			reviewJSONError(w, http.StatusServiceUnavailable, "unavailable", "Failed to verify review unlock")
			return
		}
		if !unlocked {
			reviewJSONError(w, http.StatusForbidden, "passcode_required", "Passcode unlock required")
			return
		}
	}
	if snap.Locked {
		reviewJSONError(w, http.StatusLocked, "locked", "Comments are locked for this review")
		return
	}
	var req struct {
		SectionKey  string  `json:"section_key"`
		ParentID    *string `json:"parent_id"`
		Body        string  `json:"body"`
		DisplayName string  `json:"display_name"`
	}
	if !decodePublicJSON(w, r, &req, 16<<10) {
		return
	}
	sectionKey := strings.TrimSpace(req.SectionKey)
	if !reviewSectionKeyPattern.MatchString(sectionKey) {
		reviewJSONError(w, http.StatusBadRequest, "invalid_section", "Invalid section anchor")
		return
	}
	body := strings.TrimSpace(req.Body)
	if body == "" || utf8.RuneCountInString(body) > reviewMaxCommentLen || !utf8.ValidString(body) {
		reviewJSONError(w, http.StatusBadRequest, "invalid_comment", "Comment must be 1..4000 characters")
		return
	}
	authorName := reviewer.DisplayName
	if strings.TrimSpace(req.DisplayName) != "" {
		name, err := validateDisplayName(req.DisplayName)
		if err != nil {
			reviewJSONError(w, http.StatusBadRequest, "invalid_display_name", err.Error())
			return
		}
		if name != reviewer.DisplayName {
			updated, err := store.UpdateReviewReviewerName(r.Context(), snap.ID, reviewer.ID, name)
			if err != nil {
				reviewJSONError(w, http.StatusServiceUnavailable, "unavailable", "Failed to save display name")
				return
			}
			reviewer = updated
		}
		authorName = reviewer.DisplayName
	}
	if authorName == "" {
		reviewJSONError(w, http.StatusBadRequest, "display_name_required", "Please enter a display name before commenting")
		return
	}
	if !h.review.writeLimit.allow("comment-ip:"+ipHash, 1.0/3.0, 10, now) ||
		!h.review.writeLimit.allow("comment-rev:"+reviewer.ID+":"+snap.ID, 1.0/2.0, 8, now) {
		w.Header().Set("Retry-After", "5")
		reviewJSONError(w, http.StatusTooManyRequests, "rate_limited", "Commenting too fast; please wait a moment")
		return
	}
	var parentID *string
	if req.ParentID != nil && strings.TrimSpace(*req.ParentID) != "" {
		p := strings.TrimSpace(*req.ParentID)
		parentID = &p
	}
	cid, err := reviewID()
	if err != nil {
		reviewJSONError(w, http.StatusInternalServerError, "internal", "Failed to allocate comment ID")
		return
	}
	created, err := store.CreateReviewComment(r.Context(), db.ReviewComment{
		ID:         cid,
		SnapshotID: snap.ID,
		ReviewerID: reviewer.ID,
		ParentID:   parentID,
		SectionKey: sectionKey,
		AuthorName: authorName,
		Body:       body,
		IPHash:     ipHash,
	})
	if errors.Is(err, db.ErrReviewCommentParent) {
		reviewJSONError(w, http.StatusBadRequest, "invalid_parent", "Parent comment not found")
		return
	}
	if err != nil {
		reviewJSONError(w, http.StatusServiceUnavailable, "unavailable", "Failed to save comment")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"comment": created,
		"viewer": map[string]any{
			"display_name": authorName,
			"has_name":     true,
		},
	})
}

func validateDisplayName(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f {
			return "", errors.New("display name cannot contain control characters")
		}
	}
	n := utf8.RuneCountInString(trimmed)
	if n < 1 || n > reviewMaxNameLen {
		return "", errors.New("display name must be 1..40 characters")
	}
	return trimmed, nil
}

func validateReviewPasscode(raw string) error {
	if len(raw) < reviewMinPasscodeLen || len(raw) > reviewMaxPasscodeLen {
		return fmt.Errorf("passcode must be %d..%d bytes", reviewMinPasscodeLen, reviewMaxPasscodeLen)
	}
	if strings.TrimSpace(raw) == "" {
		return errors.New("passcode cannot be blank")
	}
	return nil
}

func sanitizeAssetFilename(name, ref string) string {
	base := strings.TrimSpace(name)
	if base == "" {
		base = path.Base(strings.ReplaceAll(ref, "\\", "/"))
	}
	base = filepath.Base(base)
	base = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' || r == '"' {
			return -1
		}
		return r
	}, base)
	if base == "" || base == "." || base == ".." {
		return "asset"
	}
	if len(base) > 120 {
		base = base[:120]
	}
	return base
}

func validateAndSanitizeReviewAsset(declaredMime string, data []byte) (string, []byte, error) {
	mt, _, err := mime.ParseMediaType(declaredMime)
	if err != nil {
		mt = ""
	}
	switch mt {
	case "image/png":
		if !bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
			return "", nil, errors.New("PNG header mismatch")
		}
		return mt, data, nil
	case "image/jpeg":
		if !bytes.HasPrefix(data, []byte{0xff, 0xd8, 0xff}) {
			return "", nil, errors.New("JPEG header mismatch")
		}
		return mt, data, nil
	case "image/gif":
		if !bytes.HasPrefix(data, []byte("GIF87a")) && !bytes.HasPrefix(data, []byte("GIF89a")) {
			return "", nil, errors.New("GIF header mismatch")
		}
		return mt, data, nil
	case "image/webp":
		if len(data) < 12 || !bytes.Equal(data[:4], []byte("RIFF")) || !bytes.Equal(data[8:12], []byte("WEBP")) {
			return "", nil, errors.New("WEBP header mismatch")
		}
		return mt, data, nil
	case "image/svg+xml":
		clean, err := sanitizeSVGBytes(data)
		if err != nil {
			return "", nil, err
		}
		return mt, clean, nil
	default:
		return "", nil, errors.New("unsupported asset mime type")
	}
}

var allowedSVGElements = map[string]bool{
	"svg": true, "g": true, "path": true, "rect": true, "circle": true, "ellipse": true,
	"line": true, "polyline": true, "polygon": true, "text": true, "tspan": true,
	"defs": true, "lineargradient": true, "radialgradient": true, "stop": true,
	"clippath": true, "mask": true, "pattern": true, "marker": true, "title": true,
	"desc": true, "symbol": true, "use": true,
}

var allowedSVGAttrs = map[string]bool{
	"xmlns": true, "xmlns:xlink": true, "viewbox": true, "width": true, "height": true,
	"x": true, "y": true, "x1": true, "y1": true, "x2": true, "y2": true,
	"cx": true, "cy": true, "r": true, "rx": true, "ry": true,
	"d": true, "points": true, "transform": true, "fill": true, "fill-opacity": true,
	"fill-rule": true, "stroke": true, "stroke-width": true, "stroke-opacity": true,
	"stroke-linecap": true, "stroke-linejoin": true, "stroke-dasharray": true,
	"opacity": true, "id": true, "class": true, "preserveaspectratio": true,
	"offset": true, "stop-color": true, "stop-opacity": true,
	"gradientunits": true, "gradienttransform": true, "patternunits": true,
	"clip-path": true, "mask": true, "marker-start": true, "marker-mid": true, "marker-end": true,
	"markerwidth": true, "markerheight": true, "refx": true, "refy": true, "orient": true,
	"font-family": true, "font-size": true, "font-weight": true, "text-anchor": true,
	"dominant-baseline": true, "dx": true, "dy": true, "textlength": true,
	"href": true, "xlink:href": true, "role": true, "aria-label": true,
}

// sanitizeSVGBytes parses an SVG XML stream and strips active/scriptable elements
// (<script>, <foreignObject>, etc.), event handlers (on*), external URLs, and unsafe attributes.
func sanitizeSVGBytes(raw []byte) ([]byte, error) {
	if !utf8.Valid(raw) {
		return nil, errors.New("SVG must be valid UTF-8")
	}
	dec := xml.NewDecoder(bytes.NewReader(raw))
	var out bytes.Buffer
	enc := xml.NewEncoder(&out)
	hasRootSVG := false
	skipDepth := 0
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, errors.New("invalid SVG XML")
		}
		switch t := tok.(type) {
		case xml.StartElement:
			name := strings.ToLower(t.Name.Local)
			if skipDepth > 0 || !allowedSVGElements[name] {
				skipDepth++
				continue
			}
			if !hasRootSVG {
				if name != "svg" {
					return nil, errors.New("SVG root element must be <svg>")
				}
				hasRootSVG = true
			}
			cleanAttrs := make([]xml.Attr, 0, len(t.Attr))
			for _, a := range t.Attr {
				attrName := strings.ToLower(a.Name.Local)
				if a.Name.Space != "" && strings.ToLower(a.Name.Space) == "xlink" {
					attrName = "xlink:" + attrName
				}
				if strings.HasPrefix(attrName, "on") || !allowedSVGAttrs[attrName] {
					continue
				}
				val := strings.TrimSpace(a.Value)
				lowerVal := strings.ToLower(val)
				if attrName == "href" || attrName == "xlink:href" {
					// Only internal fragment references (#id) are permitted in frozen SVGs.
					if !strings.HasPrefix(val, "#") {
						continue
					}
				}
				if strings.Contains(lowerVal, "javascript:") || strings.Contains(lowerVal, "vbscript:") || strings.Contains(lowerVal, "data:") {
					continue
				}
				if strings.Contains(lowerVal, "url(") {
					// Only allow local fragment url(#id)
					if !strings.Contains(lowerVal, "url(#") {
						continue
					}
				}
				cleanAttrs = append(cleanAttrs, xml.Attr{Name: a.Name, Value: a.Value})
			}
			t.Attr = cleanAttrs
			if err := enc.EncodeToken(t); err != nil {
				return nil, err
			}
		case xml.EndElement:
			if skipDepth > 0 {
				skipDepth--
				continue
			}
			if err := enc.EncodeToken(t); err != nil {
				return nil, err
			}
		case xml.CharData:
			if skipDepth > 0 {
				continue
			}
			if err := enc.EncodeToken(t); err != nil {
				return nil, err
			}
		case xml.Comment, xml.Directive, xml.ProcInst:
			// Strip comments, DOCTYPE directives, and processing instructions.
			continue
		}
	}
	if !hasRootSVG {
		return nil, errors.New("missing <svg> root element")
	}
	if err := enc.Flush(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
