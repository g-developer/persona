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

// ReviewsListParams filters review shares returned by reviews.list.
type ReviewsListParams struct {
	SourceMachine  string `json:"source_machine,omitempty"`
	SourceSession  string `json:"source_session,omitempty"`
	IncludeRevoked bool   `json:"include_revoked,omitempty"`
}

// ReviewsGetParams requests one review share and optionally its comments via reviews.get.
type ReviewsGetParams struct {
	ID              string `json:"id"`
	IncludeComments bool   `json:"include_comments,omitempty"`
	SectionKey      string `json:"section_key,omitempty"`
}

// ReviewShareSummary describes one review share without exposing raw capability tokens, passcode hashes, or reviewer secrets.
type ReviewShareSummary struct {
	ID            string     `json:"id"`
	TokenPreview  string     `json:"token_preview"`
	Title         string     `json:"title"`
	Status        string     `json:"status"`
	Locked        bool       `json:"locked"`
	HasPasscode   bool       `json:"has_passcode"`
	SourceMachine string     `json:"source_machine,omitempty"`
	SourceSession string     `json:"source_session,omitempty"`
	SourceItemID  string     `json:"source_item_id,omitempty"`
	CommentCount  int        `json:"comment_count"`
	AssetCount    int        `json:"asset_count"`
	ExpiresAt     *time.Time `json:"expires_at,omitempty"`
	RevokedAt     *time.Time `json:"revoked_at,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

// ReviewShareComment describes a reviewer comment on a review share without exposing IP hashes or cookie identities.
type ReviewShareComment struct {
	ID          string    `json:"id"`
	ParentID    *string   `json:"parent_id,omitempty"`
	SectionKey  string    `json:"section_key"`
	AuthorName  string    `json:"author_name"`
	InviteLabel string    `json:"invite_label,omitempty"`
	QuoteText   string    `json:"quote_text,omitempty"`
	QuoteStart  *int      `json:"quote_start,omitempty"`
	QuoteEnd    *int      `json:"quote_end,omitempty"`
	Body        string    `json:"body"`
	CreatedAt   time.Time `json:"created_at"`
}

// ReviewsListResult answers reviews.list.
type ReviewsListResult struct {
	Reviews []ReviewShareSummary `json:"reviews"`
}

// ReviewsGetResult answers reviews.get.
type ReviewsGetResult struct {
	Review   ReviewShareSummary   `json:"review"`
	Comments []ReviewShareComment `json:"comments"`
}
