package assistant

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxInboxSourceLabel = 24

func checkInboxSourceLabel(label string) error {
	if utf8.RuneCountInString(label) > maxInboxSourceLabel || strings.ContainsFunc(label, unicode.IsControl) {
		return errors.New("inbox source labels must be at most 24 characters and contain no control characters")
	}
	return nil
}

// Omitted fields keep the task's settings. An empty string resets a setting.
type taskInboxDestination struct {
	InboxSource *string `json:"inbox_source"`
	InboxFolder *string `json:"inbox_folder"`
}

func (d taskInboxDestination) present() bool {
	return d.InboxSource != nil || d.InboxFolder != nil
}

func (d taskInboxDestination) validate() error {
	if d.InboxSource != nil {
		*d.InboxSource = strings.TrimSpace(*d.InboxSource)
		if err := checkInboxSourceLabel(*d.InboxSource); err != nil {
			return err
		}
	}
	if d.InboxFolder != nil {
		folder := normalizeFolder(*d.InboxFolder)
		if folder == "" && strings.TrimSpace(*d.InboxFolder) != "" {
			return errBadFolder
		}
		*d.InboxFolder = folder
	}
	return nil
}

func (d taskInboxDestination) apply(t *Task) {
	if d.InboxSource != nil {
		t.InboxSource = *d.InboxSource
	}
	if d.InboxFolder != nil {
		t.InboxFolder = *d.InboxFolder
	}
}
