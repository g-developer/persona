package schedule

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/i18n"
)

const (
	MaxInboxSourceLabel = 24
	folderMaxDepth      = 6
	folderMaxSegment    = 40  // runes
	folderMaxBytes      = 200 // the whole path
)

// ErrBadFolder reports an invalid inbox folder path.
var ErrBadFolder = i18n.ErrEnglish("inbox-errors.bad_folder")

// NormalizeFolder normalizes an inbox folder path: segments trimmed, inner spaces collapsed, control characters and
// empty / "." / ".." segments dropped, each segment clipped, at most folderMaxDepth levels and folderMaxBytes in all.
func NormalizeFolder(s string) string {
	var segs []string
	size := 0
	for _, seg := range strings.Split(strings.ReplaceAll(s, "\\", "/"), "/") {
		seg = strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return ' '
			}
			return r
		}, seg)
		seg = strings.Join(strings.Fields(seg), " ")
		if seg == "" || seg == "." || seg == ".." {
			continue
		}
		if utf8.RuneCountInString(seg) > folderMaxSegment {
			seg = strings.TrimSpace(string([]rune(seg)[:folderMaxSegment]))
		}
		if len(segs) == folderMaxDepth || size+len(seg)+len(segs) > folderMaxBytes {
			break
		}
		segs = append(segs, seg)
		size += len(seg)
	}
	return strings.Join(segs, "/")
}

// CheckInboxSourceLabel validates a custom inbox source label length and control characters.
func CheckInboxSourceLabel(label string) error {
	if utf8.RuneCountInString(label) > MaxInboxSourceLabel || strings.ContainsFunc(label, unicode.IsControl) {
		return errors.New("inbox source labels must be at most 24 characters and contain no control characters")
	}
	return nil
}

// taskInboxDestination carries optional inbox source label and folder overrides for scheduled tasks.
// Omitted fields keep the task's settings; an empty string resets a setting.
type taskInboxDestination struct {
	InboxSource *string `json:"inbox_source"`
	InboxFolder *string `json:"inbox_folder"`
}

func (d taskInboxDestination) Present() bool {
	return d.InboxSource != nil || d.InboxFolder != nil
}

func (d taskInboxDestination) Validate() error {
	if d.InboxSource != nil {
		*d.InboxSource = strings.TrimSpace(*d.InboxSource)
		if err := CheckInboxSourceLabel(*d.InboxSource); err != nil {
			return err
		}
	}
	if d.InboxFolder != nil {
		folder := NormalizeFolder(*d.InboxFolder)
		if folder == "" && strings.TrimSpace(*d.InboxFolder) != "" {
			return ErrBadFolder
		}
		*d.InboxFolder = folder
	}
	return nil
}

func (d taskInboxDestination) Apply(t *Task) {
	if d.InboxSource != nil {
		t.InboxSource = *d.InboxSource
	}
	if d.InboxFolder != nil {
		t.InboxFolder = *d.InboxFolder
	}
}
