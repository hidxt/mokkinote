package notes

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	// Matches Markdown tags like #work, #work/project-a, #中文标签 (preceded by start or whitespace/opening bracket).
	tagPattern      = regexp.MustCompile(`(?:^|[\s(（\[【])#([\p{L}\p{N}_\-/]{1,64})`)
	codeFenceRE     = regexp.MustCompile("(?s)```.*?```")
	inlineCodeRE    = regexp.MustCompile("`[^`]+`")
	taskItemRE      = regexp.MustCompile(`(?m)^\s*[-*+]\s+\[([ xX])\]\s+`)
	linkPatternRE   = regexp.MustCompile(`https?://[^\s)]+|\[[^\]]+\]\([^)]+\)|\[\[[^\]]+\]\]`)
	ftsTokenCleanRE = regexp.MustCompile(`[\p{L}\p{N}_]+`)
)

// ParsedContent holds server-derived metadata extracted from Markdown content.
type ParsedContent struct {
	Title              string
	Tags               []string
	HasTasks           bool
	HasIncompleteTasks bool
	HasCode            bool
	HasLinks           bool
}

// ParseMarkdown extracts title, unique normalized tags, and structural properties from content_md.
func ParseMarkdown(content string) ParsedContent {
	var out ParsedContent
	out.HasCode = strings.Contains(content, "```") || inlineCodeRE.MatchString(content)

	stripped := codeFenceRE.ReplaceAllString(content, " ")
	stripped = inlineCodeRE.ReplaceAllString(stripped, " ")

	for _, line := range strings.Split(content, "\n") {
		l := strings.TrimSpace(line)
		if l == "" {
			continue
		}
		l = strings.TrimLeft(l, "#")
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		out.Title = truncateRunes(l, 120)
		break
	}

	tagSet := make(map[string]struct{})
	matches := tagPattern.FindAllStringSubmatch(stripped, -1)
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		t := strings.Trim(m[1], "/")
		if t == "" || isAllDigits(t) {
			continue
		}
		if _, exists := tagSet[t]; !exists {
			tagSet[t] = struct{}{}
			out.Tags = append(out.Tags, t)
		}
	}
	slices.Sort(out.Tags)

	taskMatches := taskItemRE.FindAllStringSubmatch(stripped, -1)
	if len(taskMatches) > 0 {
		out.HasTasks = true
		for _, m := range taskMatches {
			if len(m) >= 2 && m[1] == " " {
				out.HasIncompleteTasks = true
				break
			}
		}
	}

	out.HasLinks = linkPatternRE.MatchString(stripped)
	return out
}

// BuildSafeFTS5Query transforms arbitrary user text into a safe, injection-proof FTS5 MATCH expression (SEC-01).
func BuildSafeFTS5Query(raw string) string {
	tokens := ftsTokenCleanRE.FindAllString(strings.TrimSpace(raw), 16)
	if len(tokens) == 0 {
		return ""
	}
	parts := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		tok = strings.ReplaceAll(tok, `"`, "")
		if tok == "" {
			continue
		}
		parts = append(parts, `"`+tok+`"*`)
	}
	return strings.Join(parts, " AND ")
}

// ReplaceTagInMarkdown replaces occurrences of #oldTag with #newTag outside fenced code blocks.
func ReplaceTagInMarkdown(content, oldTag, newTag string) string {
	oldTag = strings.TrimPrefix(strings.TrimSpace(oldTag), "#")
	newTag = strings.TrimPrefix(strings.TrimSpace(newTag), "#")
	if oldTag == "" || newTag == "" || oldTag == newTag {
		return content
	}
	re := regexp.MustCompile(`(^|[\s(（\[【])#` + regexp.QuoteMeta(oldTag) + `($|[\s)）\]】,.;:!?/])`)
	segments := strings.Split(content, "```")
	for i := 0; i < len(segments); i += 2 {
		segments[i] = re.ReplaceAllString(segments[i], "${1}#"+newTag+"${2}")
	}
	return strings.Join(segments, "```")
}

func truncateRunes(s string, maxRunes int) string {
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	var b strings.Builder
	count := 0
	for _, r := range s {
		if count >= maxRunes {
			break
		}
		b.WriteRune(r)
		count++
	}
	return b.String()
}

func isAllDigits(s string) bool {
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return len(s) > 0
}
