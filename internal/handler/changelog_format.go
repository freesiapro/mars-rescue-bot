package handler

import (
	"html"
	"regexp"
	"strings"
)

var changelogCommand = regexp.MustCompile(`/(?:mars_[a-z_]+|changelog|hyw|start)\b(?: [0-9]+)?`)

// Add markup only after splitting, so a continuation never inherits an open tag.
func changelogHTML(chunk string, capped bool) string {
	var page strings.Builder
	if capped {
		notice, rest, ok := strings.Cut(chunk, "\n\n")
		if ok {
			page.WriteString("<p><i>" + html.EscapeString(notice) + "</i></p>")
			chunk = rest
		}
	}

	header, records, _ := strings.Cut(chunk, "\n\n")
	title, continuation, _ := strings.Cut(header, "\n")
	page.WriteString("<h3>" + html.EscapeString(title) + "</h3>")
	writeChangelogItems(&page, continuation)

	latest := !strings.HasPrefix(chunk, changelogContinuation)
	for record := range strings.SplitSeq(records, "\n\n") {
		if record == "" {
			continue
		}
		heading, items, _ := strings.Cut(record, "\n")
		if latest {
			page.WriteString("<h4>" + html.EscapeString(heading) + "</h4>")
			writeChangelogItems(&page, items)
			latest = false
		} else {
			page.WriteString("<details><summary>" + html.EscapeString(heading) + "</summary>")
			writeChangelogItems(&page, items)
			page.WriteString("</details>")
		}
	}
	return page.String()
}

func writeChangelogItems(page *strings.Builder, text string) {
	inList := false
	for line := range strings.SplitSeq(text, "\n") {
		if line == "" {
			continue
		}
		bullet, ok := strings.CutPrefix(line, "• ")
		if !ok && !inList {
			page.WriteString("<p>" + html.EscapeString(line) + "</p>")
			continue
		}
		if !inList {
			page.WriteString("<ul>")
			inList = true
		}
		item := html.EscapeString(bullet)
		if label, body, found := strings.Cut(item, "："); found && utf16CodeUnits(label) <= 16 {
			item = "<b>" + label + "</b>：" + body
		}
		page.WriteString("<li>" + changelogCommand.ReplaceAllString(item, "<code>$0</code>") + "</li>")
	}
	if inList {
		page.WriteString("</ul>")
	}
}
