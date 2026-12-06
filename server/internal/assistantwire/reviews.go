package assistantwire

import "time"

// Hub-owned external document review shares exposed to the assistant over app.call.
const (
	// AppReviews is the hub's static snapshot review app.
	AppReviews = "reviews"
	// ReviewsList: ReviewsListParams -> ReviewsListResult.
	ReviewsList = "reviews.list"
	// ReviewsGet: ReviewsGetParams -> ReviewsGetResult.
	ReviewsGet = "reviews.get"
)

// Named contract ID types for static document review shares.
type (
	// ReviewShareID identifies a static document review share/snapshot.
	ReviewShareID string
	// ReviewShareSourceItemID identifies the source transcript item a share originated from.
	ReviewShareSourceItemID string
	// ReviewShareCommentID identifies a comment on a review share.
	ReviewShareCommentID string
	// ReviewShareCommentEventID identifies a resolution/activity event for a review share comment.
	ReviewShareCommentEventID string
	// ReviewShareSessionID identifies an assistant session referenced by a review event.
	ReviewShareSessionID string
)

// ReviewsListParams filters review shares returned by reviews.list.
type ReviewsListParams struct {
	SourceMachine  string `json:"source_machine,omitempty"`
	SourceSession  string `json:"source_session,omitempty"`
	IncludeRevoked bool   `json:"include_revoked,omitempty"`
}

// ReviewsGetParams requests one review share and optionally its comments via reviews.get.
type ReviewsGetParams struct {
	ID              ReviewShareID `json:"id"`
	IncludeComments bool          `json:"include_comments,omitempty"`
	SectionKey      string        `json:"section_key,omitempty"`
}

// ReviewShareSummary describes one review share without exposing raw capability tokens, passcode hashes, or reviewer secrets.
type ReviewShareSummary struct {
	ID                   ReviewShareID           `json:"id"`
	TokenPreview         string                  `json:"token_preview"`
	Title                string                  `json:"title"`
	Status               string                  `json:"status"`
	Locked               bool                    `json:"locked"`
	HasPasscode          bool                    `json:"has_passcode"`
	SourceMachine        string                  `json:"source_machine,omitempty"`
	SourceSession        string                  `json:"source_session,omitempty"`
	SourceItemID         ReviewShareSourceItemID `json:"source_item_id,omitempty"`
	SupersedesSnapshotID ReviewShareID           `json:"supersedes_snapshot_id,omitempty"`
	CommentCount         int                     `json:"comment_count"`
	UnreadCommentCount   int                     `json:"unread_comment_count"`
	OpenCommentCount     int                     `json:"open_comment_count"`
	ResolvedCommentCount int                     `json:"resolved_comment_count"`
	AssetCount           int                     `json:"asset_count"`
	ExpiresAt            *time.Time              `json:"expires_at,omitempty"`
	RevokedAt            *time.Time              `json:"revoked_at,omitempty"`
	CreatedAt            time.Time               `json:"created_at"`
	UpdatedAt            time.Time               `json:"updated_at"`
}

// ReviewShareComment describes a comment on a review share without exposing IP hashes or cookie identities.
type ReviewShareComment struct {
	ID                   ReviewShareCommentID `json:"id"`
	ParentID             *string              `json:"parent_id,omitempty"`
	SectionKey           string               `json:"section_key"`
	SectionLabel         string               `json:"section_label,omitempty"`
	AuthorName           string               `json:"author_name"`
	AuthorRole           string               `json:"author_role,omitempty"`
	Visibility           string               `json:"visibility,omitempty"`
	InviteLabel          string               `json:"invite_label,omitempty"`
	QuoteText            string               `json:"quote_text,omitempty"`
	QuoteStart           *int                 `json:"quote_start,omitempty"`
	QuoteEnd             *int                 `json:"quote_end,omitempty"`
	ResolutionStatus     string               `json:"resolution_status,omitempty"`
	ResolutionNote       string               `json:"resolution_note,omitempty"`
	ResolvedBy           string               `json:"resolved_by,omitempty"`
	ResolvedAt           *time.Time           `json:"resolved_at,omitempty"`
	ResolvedInSnapshotID ReviewShareID        `json:"resolved_in_snapshot_id,omitempty"`
	Body                 string               `json:"body"`
	CreatedAt            time.Time            `json:"created_at"`
}

// ReviewShareCommentEvent describes a resolution/activity event for a review share comment.
type ReviewShareCommentEvent struct {
	ID            ReviewShareCommentEventID `json:"id"`
	CommentID     ReviewShareCommentID      `json:"comment_id"`
	ActorRole     string                    `json:"actor_role"`
	ActorName     string                    `json:"actor_name"`
	EventKind     string                    `json:"event_kind"`
	FromStatus    string                    `json:"from_status,omitempty"`
	ToStatus      string                    `json:"to_status,omitempty"`
	Note          string                    `json:"note,omitempty"`
	RefSnapshotID ReviewShareID             `json:"ref_snapshot_id,omitempty"`
	RefSessionID  ReviewShareSessionID      `json:"ref_session_id,omitempty"`
	CreatedAt     time.Time                 `json:"created_at"`
}

// ReviewsListResult answers reviews.list.
type ReviewsListResult struct {
	Reviews []ReviewShareSummary `json:"reviews"`
}

// ReviewsGetResult answers reviews.get.
type ReviewsGetResult struct {
	Review        ReviewShareSummary        `json:"review"`
	Comments      []ReviewShareComment      `json:"comments"`
	Events        []ReviewShareCommentEvent `json:"events,omitempty"`
	SectionTitles map[string]string         `json:"section_titles,omitempty"`
}
