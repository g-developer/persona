package hub

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	mdFenceRe       = regexp.MustCompile("^(`{3,}|~{3,})\\s*([^\\s`]*)")
	mdHRRe          = regexp.MustCompile(`^(?:-{3,}|\*{3,}|_{3,})$`)
	mdHeadingRe     = regexp.MustCompile(`^(#{1,6})\s+(.+?)\s*#*$`)
	mdTableSepCell  = regexp.MustCompile(`^:?-{3,}:?$`)
	mdBlockquoteRe  = regexp.MustCompile(`^\s*>`)
	mdULRe          = regexp.MustCompile(`^\s*[-*+]\s+(.*)$`)
	mdOLRe          = regexp.MustCompile(`^\s*\d{1,9}[.)]\s+(.*)$`)
	mdSVGStartRe    = regexp.MustCompile(`(?i)^<svg\b`)
	mdSVGEndRe      = regexp.MustCompile(`(?i)</svg>\s*$`)
	mdInlineLinkRe  = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]+\)`)
	mdInlineCodeRe  = regexp.MustCompile("`([^`]+)`")
	mdInlineStyleRe = regexp.MustCompile(`\*\*([^*]+)\*\*|__([^_]+)__|\*([^*]+)\*|_([^_]+)_|~~([^~]+)~~`)
)

func splitReviewTableRow(line string) []string {
	t := strings.TrimSpace(line)
	t = strings.TrimPrefix(t, "|")
	t = strings.TrimSuffix(t, "|")
	parts := strings.Split(t, "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

func isReviewTableSeparator(line string) bool {
	cells := splitReviewTableRow(line)
	if len(cells) == 0 {
		return false
	}
	for _, c := range cells {
		if !mdTableSepCell.MatchString(c) {
			return false
		}
	}
	return true
}

func stripReviewInlineMarkdown(raw string) string {
	s := mdInlineLinkRe.ReplaceAllString(raw, "$1")
	s = mdInlineCodeRe.ReplaceAllString(s, "$1")
	for range 2 {
		s = mdInlineStyleRe.ReplaceAllStringFunc(s, func(tok string) string {
			for _, prefix := range []string{"**", "__", "~~", "*", "_"} {
				if strings.HasPrefix(tok, prefix) && strings.HasSuffix(tok, prefix) && len(tok) > 2*len(prefix) {
					return tok[len(prefix) : len(tok)-len(prefix)]
				}
			}
			return tok
		})
	}
	s = strings.Join(strings.Fields(s), " ")
	return strings.TrimSpace(s)
}

func truncateReviewSectionLabel(raw string) string {
	clean := stripReviewInlineMarkdown(raw)
	if clean == "" {
		clean = strings.TrimSpace(strings.Join(strings.Fields(raw), " "))
	}
	runes := []rune(clean)
	if len(runes) <= 72 {
		return clean
	}
	return strings.TrimSpace(string(runes[:71])) + "…"
}

// reviewSectionLabels parses markdown blocks in the same sequence as
// web/public-review/markdown.ts (sec-1 .. sec-N) and returns readable
// plain-text labels keyed by section_key.
func reviewSectionLabels(markdown string) map[string]string {
	norm := strings.ReplaceAll(markdown, "\r\n", "\n")
	norm = strings.ReplaceAll(norm, "\r", "\n")
	lines := strings.Split(norm, "\n")
	out := make(map[string]string)
	idx := 0
	secIdx := 0

	push := func(raw string) {
		secIdx++
		key := fmt.Sprintf("sec-%d", secIdx)
		out[key] = truncateReviewSectionLabel(raw)
	}

	for idx < len(lines) {
		line := lines[idx]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			idx++
			continue
		}

		if m := mdFenceRe.FindStringSubmatch(trimmed); m != nil {
			fence := m[1]
			lang := m[2]
			fenceChar := fence[:1]
			idx++
			for idx < len(lines) {
				cur := strings.TrimSpace(lines[idx])
				if strings.HasPrefix(cur, strings.Repeat(fenceChar, len(fence))) &&
					strings.TrimSpace(strings.TrimLeft(cur[len(fence):], fenceChar)) == "" {
					idx++
					break
				}
				idx++
			}
			if lang != "" {
				push("code (" + lang + ")")
			} else {
				push("code")
			}
			continue
		}

		if mdSVGStartRe.MatchString(trimmed) {
			svgLines := []string{line}
			closed := mdSVGEndRe.MatchString(trimmed)
			idx++
			for !closed && idx < len(lines) {
				svgLines = append(svgLines, lines[idx])
				if mdSVGEndRe.MatchString(strings.TrimSpace(lines[idx])) {
					closed = true
				}
				idx++
			}
			_ = svgLines
			push("diagram")
			continue
		}

		if mdHRRe.MatchString(trimmed) {
			push("---")
			idx++
			continue
		}

		if m := mdHeadingRe.FindStringSubmatch(trimmed); m != nil {
			push(m[2])
			idx++
			continue
		}

		if strings.Contains(line, "|") && idx+1 < len(lines) && isReviewTableSeparator(lines[idx+1]) {
			headers := splitReviewTableRow(line)
			idx += 2
			for idx < len(lines) && strings.Contains(lines[idx], "|") && strings.TrimSpace(lines[idx]) != "" {
				idx++
			}
			push(strings.Join(headers, " | "))
			continue
		}

		if mdBlockquoteRe.MatchString(line) {
			var qLines []string
			for idx < len(lines) && mdBlockquoteRe.MatchString(lines[idx]) {
				q := strings.TrimSpace(lines[idx])
				q = strings.TrimSpace(strings.TrimPrefix(q, ">"))
				qLines = append(qLines, q)
				idx++
			}
			if len(qLines) > 0 && qLines[0] != "" {
				push(qLines[0])
			} else {
				push("quote")
			}
			continue
		}

		ulM := mdULRe.FindStringSubmatch(line)
		olM := mdOLRe.FindStringSubmatch(line)
		if ulM != nil || olM != nil {
			ordered := olM != nil
			firstText := ""
			baseCols := 0
			for _, ch := range line {
				if ch == ' ' {
					baseCols++
				} else if ch == '\t' {
					baseCols += 4
				} else {
					break
				}
			}
			for idx < len(lines) {
				cur := lines[idx]
				mUl := mdULRe.FindStringSubmatch(cur)
				mOl := mdOLRe.FindStringSubmatch(cur)
				curOrdered := mOl != nil
				m := mUl
				if ordered {
					if mOl != nil {
						m = mOl
					}
				} else if mUl == nil && mOl != nil {
					m = mOl
				}
				if m == nil {
					break
				}
				curCols := 0
				for _, ch := range cur {
					if ch == ' ' {
						curCols++
					} else if ch == '\t' {
						curCols += 4
					} else {
						break
					}
				}
				if curCols <= baseCols && curOrdered != ordered {
					break
				}
				if firstText == "" {
					firstText = m[1]
				}
				idx++
			}
			if firstText == "" {
				firstText = "list"
			}
			push(firstText)
			continue
		}

		var pLines []string
		for idx < len(lines) {
			cur := lines[idx]
			curTrim := strings.TrimSpace(cur)
			if curTrim == "" {
				break
			}
			if len(pLines) > 0 && (mdHeadingRe.MatchString(curTrim) ||
				mdFenceRe.MatchString(curTrim) ||
				mdBlockquoteRe.MatchString(cur) ||
				mdULRe.MatchString(cur) ||
				mdOLRe.MatchString(cur) ||
				mdHRRe.MatchString(curTrim) ||
				mdSVGStartRe.MatchString(curTrim)) {
				break
			}
			pLines = append(pLines, cur)
			idx++
		}
		push(strings.Join(pLines, " "))
	}

	return out
}
