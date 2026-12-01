// Package textnorm 对文本做去重前的归一化。
// 归一化只用于生成内容键，原文不会写入数据库。
package textnorm

import (
	"net"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// DefaultMinScore 是文本参与去重所需的最小内容分。
// 汉字/假名/韩文每字 1 分，拉丁单词每个 2 分，其他文字每字母 1 分；URL 不计分。
const DefaultMinScore = 10

var urlPattern = regexp.MustCompile(`(?i)https?://[^\s<>"'，。；：！？、（）【】「」『』《》“”‘’]+`)

const urlTrailingPunct = ".,;:!?)]}，。；：！？、）】」』"

// Normalize 返回用于去重的内容表示：
//   - Unicode NFKC，统一全角/半角；
//   - 去除零宽字符、变体选择符和软连字符；
//   - 折叠空白；
//   - 非 URL 部分做 ASCII 大小写折叠并去除标点/符号；
//   - URL 交由 CanonicalizeURL 规范化。
func Normalize(input string) string {
	s := stripInvisible(input)
	s = collapseSpaces(s)

	var b strings.Builder
	last := 0
	for _, loc := range urlPattern.FindAllStringIndex(s, -1) {
		b.WriteString(normalizePlain(s[last:loc[0]]))
		raw := strings.TrimRight(s[loc[0]:loc[1]], urlTrailingPunct)
		if canonical, ok := CanonicalizeURL(raw); ok {
			b.WriteString(" ")
			b.WriteString(canonical)
			b.WriteString(" ")
		} else {
			b.WriteString(normalizePlain(raw))
		}
		last = loc[1]
	}
	b.WriteString(normalizePlain(s[last:]))

	return collapseSpaces(strings.TrimSpace(b.String()))
}

// HasEnoughContent 报告归一化结果的内容分是否达到 DefaultMinScore。
// 纯 URL、纯表情、纯标点都会返回 false。
func HasEnoughContent(normalized string) bool {
	return ContentScore(normalized) >= DefaultMinScore
}

// ContentScore 返回归一化文本的内容分，计数前先去掉 URL。
//   - 汉字、平假名、片假名、韩文：每个字 1 分；
//   - 拉丁单词：由拉丁字母、数字和组合记号组成的连续 token，每个 2 分；
//     单字母词和纯数字 token 都算一个单词；
//   - 其他文字（西里尔、阿拉伯等）：每个字母 1 分，与旧版按字母计数的口径一致；
//   - 空白、标点、符号、emoji 和组合记号本身不计分。
func ContentScore(normalized string) int {
	stripped := urlPattern.ReplaceAllString(normalized, " ")
	score := 0
	inLatinWord := false
	wordHasContent := false
	flushWord := func() {
		if inLatinWord && wordHasContent {
			score += 2
		}
		inLatinWord = false
		wordHasContent = false
	}

	for _, r := range stripped {
		switch {
		case isCJK(r):
			flushWord()
			score++
		case isLatinLetter(r):
			inLatinWord = true
			wordHasContent = true
		case unicode.IsDigit(r):
			inLatinWord = true
			wordHasContent = true
		case unicode.IsMark(r):
			// 组合记号附着在前面的字符上，不单独计分。
		case unicode.IsLetter(r):
			flushWord()
			score++
		default:
			flushWord()
		}
	}
	flushWord()
	return score
}

func isCJK(r rune) bool {
	return unicode.Is(unicode.Han, r) ||
		unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) ||
		unicode.Is(unicode.Hangul, r)
}

func isLatinLetter(r rune) bool {
	return unicode.IsLetter(r) && unicode.Is(unicode.Latin, r)
}

// IsRepeatedSingleRune 报告归一化文本是否由同一个字符重复组成。
// 标点已在 Normalize 中删除；空白也会参与比较，因此含空白的文本不算。
func IsRepeatedSingleRune(normalized string) bool {
	var first rune
	found := false
	for _, r := range normalized {
		if !found {
			first = r
			found = true
			continue
		}
		if r != first {
			return false
		}
	}
	return found
}

// IsRepeatedSpam 报告归一化文本是否属于无意义重复刷屏：
//  1. 忽略空白后全部由同一个字符重复组成（如 "6 6 6 6 6"、"哈哈哈 哈哈哈 哈"）；
//  2. 按空白分词后包含至少 2 个词且所有词完全相同（如 "ha ha ha ha ha"、"收到 收到 收到 收到"）；
//  3. 忽略空白后整串由长度为 1–3 个字符的短单元严格重复至少 3 次构成（如 "笑死笑死笑死笑死笑死"、"hahahahaha"）。
func IsRepeatedSpam(normalized string) bool {
	if IsRepeatedSingleRune(normalized) {
		return true
	}
	fields := strings.Fields(normalized)
	if len(fields) == 0 {
		return false
	}
	if len(fields) >= 2 {
		allSame := true
		for _, f := range fields[1:] {
			if f != fields[0] {
				allSame = false
				break
			}
		}
		if allSame {
			return true
		}
	}

	compact := strings.Join(fields, "")
	runes := []rune(compact)
	if len(runes) == 0 {
		return false
	}
	for unitLen := 1; unitLen <= 3; unitLen++ {
		if len(runes) < unitLen*3 || len(runes)%unitLen != 0 {
			continue
		}
		matched := true
		for i := unitLen; i < len(runes); i++ {
			if runes[i] != runes[i%unitLen] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

func normalizePlain(s string) string {
	s = asciiLower(norm.NFKC.String(s))
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case unicode.IsLetter(r), unicode.IsDigit(r), unicode.IsMark(r), unicode.IsSpace(r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

// CanonicalizeURL 对包含 scheme 和 host 的 URL 做去重规范化：
//   - 小写 scheme 与 host，去掉 http:80 / https:443 默认端口，去掉路径末尾 `/`；
//   - 清理明确无内容语义的通用追踪参数与主流平台分享追踪参数，并按 key 排序 query；
//   - 统一 X/Twitter 镜像域名（twitter.com/fxtwitter/vxtwitter/fixupx）的推文链接为 x.com；
//   - 统一 youtu.be/<id> 与 m.youtube.com/www.youtube.com 为 youtube.com；
//   - 统一 bilibili.com/m.bilibili.com 的 /video/... 为 www.bilibili.com；
//   - 保留 SPA 路由 fragment（#/ 或 #! 开头），去掉其余锚点及文字高亮片段。
func CanonicalizeURL(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", false
	}

	u.Scheme = strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if (u.Scheme == "http" && port == "80") || (u.Scheme == "https" && port == "443") {
		port = ""
	}
	if u.Path != "" {
		u.Path = strings.TrimRight(u.Path, "/")
	}

	query := u.Query()
	for key := range query {
		if isTrackingParam(key) {
			query.Del(key)
		}
	}

	host, u.Path = canonicalizePlatformURL(host, u.Path, query)
	u.Host = formatHostPort(host, port)

	if !isSPARouteFragment(u.Fragment) {
		u.Fragment = ""
	}

	keys := make([]string, 0, len(query))
	for key := range query {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	parts := make([]string, 0, len(query))
	for _, key := range keys {
		for _, value := range query[key] {
			parts = append(parts, url.QueryEscape(key)+"="+url.QueryEscape(value))
		}
	}
	u.RawQuery = strings.Join(parts, "&")

	return u.String(), true
}

func formatHostPort(host, port string) string {
	if port != "" {
		return net.JoinHostPort(host, port)
	}
	if strings.Contains(host, ":") {
		return "[" + host + "]"
	}
	return host
}

func isSPARouteFragment(frag string) bool {
	return strings.HasPrefix(frag, "/") || strings.HasPrefix(frag, "!")
}

func canonicalizePlatformURL(host, path string, query url.Values) (string, string) {
	switch host {
	case "x.com", "www.x.com", "mobile.x.com",
		"twitter.com", "www.twitter.com", "mobile.twitter.com",
		"fxtwitter.com", "www.fxtwitter.com",
		"vxtwitter.com", "www.vxtwitter.com",
		"fixupx.com", "www.fixupx.com":
		query.Del("s")
		query.Del("t")
		if normPath, ok := normalizeXTweetPath(path); ok {
			return "x.com", normPath
		}
	case "youtube.com", "www.youtube.com", "m.youtube.com":
		query.Del("si")
		query.Del("feature")
		query.Del("pp")
		return "youtube.com", path
	case "youtu.be":
		query.Del("si")
		query.Del("feature")
		query.Del("pp")
		trimmed := strings.Trim(path, "/")
		if trimmed != "" && !strings.Contains(trimmed, "/") {
			if query.Get("v") == "" {
				query.Set("v", trimmed)
			}
			return "youtube.com", "/watch"
		}
	case "bilibili.com", "www.bilibili.com", "m.bilibili.com":
		query.Del("ts")
		query.Del("mid")
		query.Del("up_id")
		if path == "/video" || strings.HasPrefix(path, "/video/") {
			return "www.bilibili.com", path
		}
	}
	return host, path
}

func normalizeXTweetPath(path string) (string, bool) {
	trimmed := strings.Trim(path, "/")
	if trimmed == "" {
		return "", false
	}
	segs := strings.Split(trimmed, "/")
	if len(segs) < 3 {
		return "", false
	}
	if segs[0] == "" {
		return "", false
	}
	kind := strings.ToLower(segs[1])
	if kind != "status" && kind != "statuses" {
		return "", false
	}
	if !isAllASCIIDigits(segs[2]) {
		return "", false
	}
	out := []string{strings.ToLower(segs[0]), "status", segs[2]}
	if len(segs) == 5 {
		mediaKind := strings.ToLower(segs[3])
		if (mediaKind == "photo" || mediaKind == "video") && isAllASCIIDigits(segs[4]) {
			out = append(out, mediaKind, segs[4])
		} else {
			return "", false
		}
	} else if len(segs) != 3 {
		return "", false
	}
	return "/" + strings.Join(out, "/"), true
}

func isAllASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isTrackingParam(key string) bool {
	key = strings.ToLower(key)
	switch key {
	case "fbclid", "gclid", "dclid", "msclkid", "ttclid", "yclid",
		"mc_cid", "mc_eid",
		"spm", "spm_id_from", "from_spmid", "vd_source",
		"share_source", "share_medium", "share_plat", "share_session_id", "share_tag", "share_times", "share_from",
		"buvid", "bbid", "is_story_h5", "unique_k", "plat_id",
		"igshid", "igsh", "ref_src", "ref_url", "from":
		return true
	}
	return strings.HasPrefix(key, "utm_")
}

func stripInvisible(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == 0x00AD: // soft hyphen
			continue
		case r >= 0x200B && r <= 0x200F: // zero-width and direction marks
			continue
		case r >= 0x202A && r <= 0x202E: // bidi embedding/override
			continue
		case r >= 0x2060 && r <= 0x2064: // word joiner and invisible operators
			continue
		case r == 0xFEFF: // BOM / zero-width no-break space
			continue
		case r >= 0xFE00 && r <= 0xFE0F: // variation selectors
			continue
		case r >= 0xE0100 && r <= 0xE01EF: // variation selectors supplement
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func collapseSpaces(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	space := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			if !space {
				b.WriteByte(' ')
				space = true
			}
			continue
		}
		space = false
		b.WriteRune(r)
	}
	return b.String()
}

func asciiLower(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r >= 'A' && r <= 'Z' {
			r += 'a' - 'A'
		}
		b.WriteRune(r)
	}
	return b.String()
}
