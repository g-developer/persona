package db

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

var (
	ErrReviewNotFound      = errors.New("review snapshot not found")
	ErrReviewCommentParent = errors.New("review comment parent not found")
)

type ReviewSnapshot struct {
	ID                string     `json:"id"`
	TokenHash         string     `json:"-"`
	TokenPreview      string     `json:"token_preview"`
	Title             string     `json:"title"`
	Markdown          string     `json:"markdown,omitempty"`
	SourceMachine     string     `json:"source_machine,omitempty"`
	SourceSession     string     `json:"source_session,omitempty"`
	SourceItemID      string     `json:"source_item_id,omitempty"`
	OwnerCredentialID string     `json:"owner_credential_id,omitempty"`
	PasscodeHash      string     `json:"-"`
	PasscodeVersion   int        `json:"-"`
	HasPasscode       bool       `json:"has_passcode"`
	Locked            bool       `json:"locked"`
	ExpiresAt         *time.Time `json:"expires_at,omitempty"`
	RevokedAt         *time.Time `json:"revoked_at,omitempty"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
	CommentCount      int        `json:"comment_count"`
	AssetCount        int        `json:"asset_count"`
}

type ReviewSnapshotAsset struct {
	ID          string    `json:"id"`
	SnapshotID  string    `json:"-"`
	OriginalRef string    `json:"original_ref"`
	Filename    string    `json:"filename"`
	MimeType    string    `json:"mime_type"`
	SizeBytes   int       `json:"size_bytes"`
	SHA256      string    `json:"sha256,omitempty"`
	Data        []byte    `json:"-"`
	CreatedAt   time.Time `json:"created_at,omitempty"`
}

type ReviewReviewerIdentity struct {
	ID          string    `json:"id"`
	CookieHash  string    `json:"-"`
	DisplayName string    `json:"display_name"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	LastSeenAt  time.Time `json:"last_seen_at"`
}

type ReviewComment struct {
	ID         string    `json:"id"`
	SnapshotID string    `json:"-"`
	ReviewerID string    `json:"-"`
	ParentID   *string   `json:"parent_id"`
	SectionKey string    `json:"section_key"`
	AuthorName string    `json:"author_name"`
	Body       string    `json:"body"`
	IPHash     string    `json:"-"`
	IsMine     bool      `json:"is_mine"`
	CreatedAt  time.Time `json:"created_at"`
}

type ReviewSnapshotUpdate struct {
	Title         *string
	Locked        *bool
	PasscodeHash  *string
	BumpPasscode  bool
	ExpiresAt     *time.Time
	ClearExpiry   bool
}

func (d *DB) CreateReviewSnapshot(ctx context.Context, snap ReviewSnapshot, assets []ReviewSnapshotAsset) (ReviewSnapshot, error) {
	var created ReviewSnapshot
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			INSERT INTO review_snapshots (
				id, token_hash, token_preview, title, markdown,
				source_machine, source_session, source_item_id, owner_credential_id,
				passcode_hash, passcode_version, locked, expires_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
			RETURNING id, token_hash, token_preview, title, markdown,
				source_machine, source_session, source_item_id, owner_credential_id,
				passcode_hash, passcode_version, locked, expires_at, revoked_at, created_at, updated_at`,
			snap.ID, snap.TokenHash, snap.TokenPreview, snap.Title, snap.Markdown,
			snap.SourceMachine, snap.SourceSession, snap.SourceItemID, snap.OwnerCredentialID,
			snap.PasscodeHash, snap.PasscodeVersion, snap.Locked, snap.ExpiresAt,
		).Scan(
			&created.ID, &created.TokenHash, &created.TokenPreview, &created.Title, &created.Markdown,
			&created.SourceMachine, &created.SourceSession, &created.SourceItemID, &created.OwnerCredentialID,
			&created.PasscodeHash, &created.PasscodeVersion, &created.Locked, &created.ExpiresAt, &created.RevokedAt,
			&created.CreatedAt, &created.UpdatedAt,
		)
		if err != nil {
			return err
		}
		created.HasPasscode = created.PasscodeHash != ""
		created.AssetCount = len(assets)
		for _, a := range assets {
			if _, err := tx.Exec(ctx, `
				INSERT INTO review_snapshot_assets (id, snapshot_id, original_ref, filename, mime_type, size_bytes, sha256, data)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
				a.ID, created.ID, a.OriginalRef, a.Filename, a.MimeType, a.SizeBytes, a.SHA256, a.Data,
			); err != nil {
				return err
			}
		}
		return nil
	})
	return created, err
}

func (d *DB) ListReviewSnapshots(ctx context.Context, sourceMachine, sourceSession string) ([]ReviewSnapshot, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT s.id, s.token_preview, s.title,
			s.source_machine, s.source_session, s.source_item_id, s.owner_credential_id,
			(s.passcode_hash <> ''), s.locked, s.expires_at, s.revoked_at, s.created_at, s.updated_at,
			(SELECT count(*) FROM review_comments c WHERE c.snapshot_id = s.id),
			(SELECT count(*) FROM review_snapshot_assets a WHERE a.snapshot_id = s.id)
		FROM review_snapshots s
		WHERE ($1 = '' OR s.source_machine = $1)
		  AND ($2 = '' OR s.source_session = $2)
		ORDER BY s.created_at DESC, s.id DESC
		LIMIT 200`,
		sourceMachine, sourceSession,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ReviewSnapshot{}
	for rows.Next() {
		var s ReviewSnapshot
		if err := rows.Scan(
			&s.ID, &s.TokenPreview, &s.Title,
			&s.SourceMachine, &s.SourceSession, &s.SourceItemID, &s.OwnerCredentialID,
			&s.HasPasscode, &s.Locked, &s.ExpiresAt, &s.RevokedAt, &s.CreatedAt, &s.UpdatedAt,
			&s.CommentCount, &s.AssetCount,
		); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (d *DB) ReviewSnapshotByID(ctx context.Context, id string) (*ReviewSnapshot, []ReviewSnapshotAsset, []ReviewComment, error) {
	var s ReviewSnapshot
	err := d.pool.QueryRow(ctx, `
		SELECT id, token_preview, title, markdown,
			source_machine, source_session, source_item_id, owner_credential_id,
			passcode_hash, passcode_version, locked, expires_at, revoked_at, created_at, updated_at
		FROM review_snapshots WHERE id = $1`, id,
	).Scan(
		&s.ID, &s.TokenPreview, &s.Title, &s.Markdown,
		&s.SourceMachine, &s.SourceSession, &s.SourceItemID, &s.OwnerCredentialID,
		&s.PasscodeHash, &s.PasscodeVersion, &s.Locked, &s.ExpiresAt, &s.RevokedAt, &s.CreatedAt, &s.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil, ErrReviewNotFound
	}
	if err != nil {
		return nil, nil, nil, err
	}
	s.HasPasscode = s.PasscodeHash != ""
	assets, err := d.reviewAssetsMeta(ctx, s.ID)
	if err != nil {
		return nil, nil, nil, err
	}
	comments, err := d.reviewComments(ctx, s.ID, "")
	if err != nil {
		return nil, nil, nil, err
	}
	s.AssetCount = len(assets)
	s.CommentCount = len(comments)
	return &s, assets, comments, nil
}

func (d *DB) ReviewSnapshotByTokenHash(ctx context.Context, tokenHash string) (*ReviewSnapshot, error) {
	var s ReviewSnapshot
	err := d.pool.QueryRow(ctx, `
		SELECT id, token_hash, token_preview, title, markdown,
			source_machine, source_session, source_item_id, owner_credential_id,
			passcode_hash, passcode_version, locked, expires_at, revoked_at, created_at, updated_at
		FROM review_snapshots WHERE token_hash = $1`, tokenHash,
	).Scan(
		&s.ID, &s.TokenHash, &s.TokenPreview, &s.Title, &s.Markdown,
		&s.SourceMachine, &s.SourceSession, &s.SourceItemID, &s.OwnerCredentialID,
		&s.PasscodeHash, &s.PasscodeVersion, &s.Locked, &s.ExpiresAt, &s.RevokedAt, &s.CreatedAt, &s.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrReviewNotFound
	}
	if err != nil {
		return nil, err
	}
	s.HasPasscode = s.PasscodeHash != ""
	return &s, nil
}

func (d *DB) UpdateReviewSnapshot(ctx context.Context, id string, upd ReviewSnapshotUpdate) (*ReviewSnapshot, error) {
	var updated ReviewSnapshot
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		var cur ReviewSnapshot
		err := tx.QueryRow(ctx, `
			SELECT id, token_preview, title, markdown,
				source_machine, source_session, source_item_id, owner_credential_id,
				passcode_hash, passcode_version, locked, expires_at, revoked_at, created_at, updated_at
			FROM review_snapshots WHERE id = $1 FOR UPDATE`, id,
		).Scan(
			&cur.ID, &cur.TokenPreview, &cur.Title, &cur.Markdown,
			&cur.SourceMachine, &cur.SourceSession, &cur.SourceItemID, &cur.OwnerCredentialID,
			&cur.PasscodeHash, &cur.PasscodeVersion, &cur.Locked, &cur.ExpiresAt, &cur.RevokedAt, &cur.CreatedAt, &cur.UpdatedAt,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrReviewNotFound
		}
		if err != nil {
			return err
		}
		if upd.Title != nil {
			cur.Title = *upd.Title
		}
		if upd.Locked != nil {
			cur.Locked = *upd.Locked
		}
		if upd.PasscodeHash != nil {
			cur.PasscodeHash = *upd.PasscodeHash
		}
		if upd.BumpPasscode {
			cur.PasscodeVersion++
		}
		if upd.ClearExpiry {
			cur.ExpiresAt = nil
		} else if upd.ExpiresAt != nil {
			t := *upd.ExpiresAt
			cur.ExpiresAt = &t
		}
		err = tx.QueryRow(ctx, `
			UPDATE review_snapshots
			SET title = $2, locked = $3, passcode_hash = $4, passcode_version = $5, expires_at = $6, updated_at = now()
			WHERE id = $1
			RETURNING id, token_preview, title,
				source_machine, source_session, source_item_id, owner_credential_id,
				(passcode_hash <> ''), passcode_version, locked, expires_at, revoked_at, created_at, updated_at,
				(SELECT count(*) FROM review_comments c WHERE c.snapshot_id = review_snapshots.id),
				(SELECT count(*) FROM review_snapshot_assets a WHERE a.snapshot_id = review_snapshots.id)`,
			id, cur.Title, cur.Locked, cur.PasscodeHash, cur.PasscodeVersion, cur.ExpiresAt,
		).Scan(
			&updated.ID, &updated.TokenPreview, &updated.Title,
			&updated.SourceMachine, &updated.SourceSession, &updated.SourceItemID, &updated.OwnerCredentialID,
			&updated.HasPasscode, &updated.PasscodeVersion, &updated.Locked, &updated.ExpiresAt, &updated.RevokedAt,
			&updated.CreatedAt, &updated.UpdatedAt, &updated.CommentCount, &updated.AssetCount,
		)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &updated, nil
}

func (d *DB) RevokeReviewSnapshot(ctx context.Context, id string) (*ReviewSnapshot, error) {
	var s ReviewSnapshot
	err := d.pool.QueryRow(ctx, `
		UPDATE review_snapshots
		SET revoked_at = COALESCE(revoked_at, now()), updated_at = now()
		WHERE id = $1
		RETURNING id, token_preview, title,
			source_machine, source_session, source_item_id, owner_credential_id,
			(passcode_hash <> ''), passcode_version, locked, expires_at, revoked_at, created_at, updated_at,
			(SELECT count(*) FROM review_comments c WHERE c.snapshot_id = review_snapshots.id),
			(SELECT count(*) FROM review_snapshot_assets a WHERE a.snapshot_id = review_snapshots.id)`, id,
	).Scan(
		&s.ID, &s.TokenPreview, &s.Title,
		&s.SourceMachine, &s.SourceSession, &s.SourceItemID, &s.OwnerCredentialID,
		&s.HasPasscode, &s.PasscodeVersion, &s.Locked, &s.ExpiresAt, &s.RevokedAt,
		&s.CreatedAt, &s.UpdatedAt, &s.CommentCount, &s.AssetCount,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrReviewNotFound
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

func (d *DB) ReviewSnapshotAssetsMeta(ctx context.Context, snapshotID string) ([]ReviewSnapshotAsset, error) {
	return d.reviewAssetsMeta(ctx, snapshotID)
}

func (d *DB) reviewAssetsMeta(ctx context.Context, snapshotID string) ([]ReviewSnapshotAsset, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT id, original_ref, filename, mime_type, size_bytes, sha256, created_at
		FROM review_snapshot_assets
		WHERE snapshot_id = $1
		ORDER BY created_at ASC, id ASC`, snapshotID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ReviewSnapshotAsset{}
	for rows.Next() {
		var a ReviewSnapshotAsset
		a.SnapshotID = snapshotID
		if err := rows.Scan(&a.ID, &a.OriginalRef, &a.Filename, &a.MimeType, &a.SizeBytes, &a.SHA256, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (d *DB) ReviewSnapshotAsset(ctx context.Context, snapshotID, assetID string) (*ReviewSnapshotAsset, error) {
	var a ReviewSnapshotAsset
	a.SnapshotID = snapshotID
	err := d.pool.QueryRow(ctx, `
		SELECT id, original_ref, filename, mime_type, size_bytes, sha256, data, created_at
		FROM review_snapshot_assets
		WHERE snapshot_id = $1 AND id = $2`, snapshotID, assetID,
	).Scan(&a.ID, &a.OriginalRef, &a.Filename, &a.MimeType, &a.SizeBytes, &a.SHA256, &a.Data, &a.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrReviewNotFound
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func (d *DB) ReviewReviewerByCookieHash(ctx context.Context, cookieHash string) (*ReviewReviewerIdentity, error) {
	var r ReviewReviewerIdentity
	err := d.pool.QueryRow(ctx, `
		UPDATE review_reviewer_identities
		SET last_seen_at = now()
		WHERE cookie_hash = $1
		RETURNING id, cookie_hash, display_name, created_at, updated_at, last_seen_at`, cookieHash,
	).Scan(&r.ID, &r.CookieHash, &r.DisplayName, &r.CreatedAt, &r.UpdatedAt, &r.LastSeenAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (d *DB) CreateReviewReviewer(ctx context.Context, id, cookieHash string) (*ReviewReviewerIdentity, error) {
	var r ReviewReviewerIdentity
	err := d.pool.QueryRow(ctx, `
		INSERT INTO review_reviewer_identities (id, cookie_hash)
		VALUES ($1, $2)
		RETURNING id, cookie_hash, display_name, created_at, updated_at, last_seen_at`, id, cookieHash,
	).Scan(&r.ID, &r.CookieHash, &r.DisplayName, &r.CreatedAt, &r.UpdatedAt, &r.LastSeenAt)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (d *DB) UpdateReviewReviewerName(ctx context.Context, snapshotID, reviewerID, displayName string) (*ReviewReviewerIdentity, error) {
	var r ReviewReviewerIdentity
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			UPDATE review_reviewer_identities
			SET display_name = $2, updated_at = now(), last_seen_at = now()
			WHERE id = $1
			RETURNING id, cookie_hash, display_name, created_at, updated_at, last_seen_at`,
			reviewerID, displayName,
		).Scan(&r.ID, &r.CookieHash, &r.DisplayName, &r.CreatedAt, &r.UpdatedAt, &r.LastSeenAt)
		if err != nil {
			return err
		}
		if snapshotID != "" {
			if _, err := tx.Exec(ctx, `
				UPDATE review_comments
				SET author_name = $3
				WHERE snapshot_id = $1 AND reviewer_id = $2`,
				snapshotID, reviewerID, displayName,
			); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (d *DB) IsReviewUnlocked(ctx context.Context, snapshotID, reviewerID string, passcodeVersion int) (bool, error) {
	var ok bool
	err := d.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM review_snapshot_unlocks
			WHERE snapshot_id = $1 AND reviewer_id = $2 AND passcode_version = $3
		)`, snapshotID, reviewerID, passcodeVersion,
	).Scan(&ok)
	return ok, err
}

func (d *DB) RecordReviewUnlock(ctx context.Context, snapshotID, reviewerID string, passcodeVersion int) error {
	_, err := d.pool.Exec(ctx, `
		INSERT INTO review_snapshot_unlocks (snapshot_id, reviewer_id, passcode_version)
		VALUES ($1, $2, $3)
		ON CONFLICT (snapshot_id, reviewer_id)
		DO UPDATE SET passcode_version = EXCLUDED.passcode_version, unlocked_at = now()`,
		snapshotID, reviewerID, passcodeVersion,
	)
	return err
}

func (d *DB) ReviewComments(ctx context.Context, snapshotID, viewerReviewerID string) ([]ReviewComment, error) {
	return d.reviewComments(ctx, snapshotID, viewerReviewerID)
}

func (d *DB) reviewComments(ctx context.Context, snapshotID, viewerReviewerID string) ([]ReviewComment, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT id, snapshot_id, reviewer_id, parent_id, section_key, author_name, body, created_at
		FROM review_comments
		WHERE snapshot_id = $1
		ORDER BY created_at ASC, id ASC`, snapshotID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ReviewComment{}
	for rows.Next() {
		var c ReviewComment
		if err := rows.Scan(&c.ID, &c.SnapshotID, &c.ReviewerID, &c.ParentID, &c.SectionKey, &c.AuthorName, &c.Body, &c.CreatedAt); err != nil {
			return nil, err
		}
		c.IsMine = viewerReviewerID != "" && c.ReviewerID == viewerReviewerID
		out = append(out, c)
	}
	return out, rows.Err()
}

func (d *DB) CreateReviewComment(ctx context.Context, c ReviewComment) (ReviewComment, error) {
	var created ReviewComment
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if c.ParentID != nil && *c.ParentID != "" {
			var exists bool
			if err := tx.QueryRow(ctx, `
				SELECT EXISTS (SELECT 1 FROM review_comments WHERE snapshot_id = $1 AND id = $2)`,
				c.SnapshotID, *c.ParentID,
			).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				return ErrReviewCommentParent
			}
		}
		err := tx.QueryRow(ctx, `
			INSERT INTO review_comments (id, snapshot_id, reviewer_id, parent_id, section_key, author_name, body, ip_hash)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
			RETURNING id, snapshot_id, reviewer_id, parent_id, section_key, author_name, body, created_at`,
			c.ID, c.SnapshotID, c.ReviewerID, c.ParentID, c.SectionKey, c.AuthorName, c.Body, c.IPHash,
		).Scan(&created.ID, &created.SnapshotID, &created.ReviewerID, &created.ParentID, &created.SectionKey, &created.AuthorName, &created.Body, &created.CreatedAt)
		if err != nil {
			return err
		}
		created.IsMine = true
		return nil
	})
	return created, err
}
