package db

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestReviewSnapshotStructsOmitSecretsFromJSON(t *testing.T) {
	now := time.Now().UTC()
	snap := ReviewSnapshot{
		ID:           "rev-1",
		TokenHash:    strings.Repeat("a", 64),
		TokenPreview: "abcd…wxyz",
		Title:        "Doc",
		PasscodeHash: "$argon2id$secret",
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if strings.Contains(s, strings.Repeat("a", 64)) || strings.Contains(s, "$argon2id$secret") {
		t.Fatalf("ReviewSnapshot leaked secret fields in JSON: %s", s)
	}

	comment := ReviewComment{
		ID:         "c-1",
		SnapshotID: "rev-1",
		ReviewerID: "r-1",
		SectionKey: "sec-1",
		AuthorName: "Alice",
		Body:       "Looks good",
		IPHash:     strings.Repeat("b", 64),
		CreatedAt:  now,
	}
	cb, err := json.Marshal(comment)
	if err != nil {
		t.Fatal(err)
	}
	cs := string(cb)
	if strings.Contains(cs, strings.Repeat("b", 64)) || strings.Contains(cs, "r-1") {
		t.Fatalf("ReviewComment leaked private fields in JSON: %s", cs)
	}
}

func TestReviewSnapshotsRoundTripWithLiveDB(t *testing.T) {
	rawURL := freshDatabase(t)
	d, err := Open(t.Context(), rawURL, HubSet)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	snap := ReviewSnapshot{
		ID:           "snap-1",
		TokenHash:    strings.Repeat("a", 64),
		TokenPreview: "tok1…tok2",
		Title:        "Review Doc",
		Markdown:     "# Title\n\n![img](./pic.png)",
	}
	asset := ReviewSnapshotAsset{
		ID:          "asset-1",
		OriginalRef: "./pic.png",
		Filename:    "pic.png",
		MimeType:    "image/png",
		SizeBytes:   4,
		SHA256:      strings.Repeat("c", 64),
		Data:        []byte{0x89, 'P', 'N', 'G'},
	}
	created, err := d.CreateReviewSnapshot(t.Context(), snap, []ReviewSnapshotAsset{asset})
	if err != nil {
		t.Fatal(err)
	}
	if created.ID != "snap-1" || created.AssetCount != 1 {
		t.Fatalf("unexpected created snapshot: %+v", created)
	}

	reviewer, err := d.CreateReviewReviewer(t.Context(), "revr-1", strings.Repeat("d", 64))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.UpdateReviewReviewerName(t.Context(), created.ID, reviewer.ID, "Bob"); err != nil {
		t.Fatal(err)
	}
	c1, err := d.CreateReviewComment(t.Context(), ReviewComment{
		ID:         "c1",
		SnapshotID: created.ID,
		ReviewerID: reviewer.ID,
		SectionKey: "sec-1",
		AuthorName: "Bob",
		Body:       "First comment",
		IPHash:     strings.Repeat("e", 64),
	})
	if err != nil {
		t.Fatal(err)
	}
	c2, err := d.CreateReviewComment(t.Context(), ReviewComment{
		ID:         "c2",
		SnapshotID: created.ID,
		ReviewerID: reviewer.ID,
		ParentID:   &c1.ID,
		SectionKey: "sec-1",
		AuthorName: "Bob",
		Body:       "Reply",
		IPHash:     strings.Repeat("e", 64),
	})
	if err != nil {
		t.Fatal(err)
	}
	if c2.ParentID == nil || *c2.ParentID != c1.ID {
		t.Fatalf("unexpected reply parent: %+v", c2)
	}
	if _, err := d.RevokeReviewSnapshot(t.Context(), created.ID); err != nil {
		t.Fatal(err)
	}
}
