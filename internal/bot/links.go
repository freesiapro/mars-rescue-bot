package bot

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"gopkg.in/telebot.v4"
	"mars-rescue-bot/internal/textnorm"
)

const linkContentKeyPrefix = "link:v1:"

// linkPattern 与 textnorm.urlPattern 保持一致，排除空白和中文/全角标点，
// 避免紧邻中文正文的链接把后续正文吞进 URL。
var linkPattern = regexp.MustCompile(`(?i)https?://[^\s<>"'，。；：！？、（）【】「」『』《》“”‘’]+`)

// 与 textnorm.Normalize 相同的句末标点集合。
const linkTrailingPunct = ".,;:!?)]}，。；：！？、）】」』"

// messageLinkURLs 判断整条消息是否只有链接，并返回按出现顺序排列的链接。
func messageLinkURLs(msg *telebot.Message) ([]string, bool) {
	urls, pure := extractMessageURLs(msg)
	if !pure || len(urls) == 0 {
		return nil, false
	}
	return urls, true
}

// extractMessageURLs 提取消息中出现的所有链接，并报告整条消息是否“只有链接”（即链接外无字母和数字）。
//
// 支持普通文本消息（Entities 中的 url / text_link 与裸 URL）以及 Bot API 10.1
// 富文本消息（RichMessage 块树中的 url / text_link 节点与文本片段中的裸 URL）。
func extractMessageURLs(msg *telebot.Message) (urls []string, pureLink bool) {
	if msg == nil {
		return nil, false
	}
	if msg.RichMessage != nil {
		return extractRichMessageURLs(msg.RichMessage)
	}
	return extractPlainTextURLs(msg.Text, msg.Entities)
}

func extractPlainTextURLs(raw string, entities telebot.Entities) ([]string, bool) {
	if strings.TrimSpace(raw) == "" {
		return nil, false
	}

	runes := []rune(raw)
	unitToRune := utf16UnitToRuneIndex(runes)
	covered := make([]bool, len(runes))
	var links []collectedLink

	for _, entity := range entities {
		if entity.Type != telebot.EntityURL && entity.Type != telebot.EntityTextLink {
			continue
		}
		start, end := entityRuneRange(entity, len(runes), unitToRune)
		if start >= end {
			continue
		}
		var rawURL string
		if entity.Type == telebot.EntityTextLink {
			rawURL = strings.TrimSpace(entity.URL)
		} else {
			rawURL = strings.TrimSpace(string(runes[start:end]))
		}
		if rawURL == "" {
			continue
		}
		links = append(links, collectedLink{start: start, url: rawURL})
		for i := start; i < end; i++ {
			covered[i] = true
		}
	}

	for _, loc := range linkPattern.FindAllStringIndex(raw, -1) {
		match := raw[loc[0]:loc[1]]
		trimmed := strings.TrimRight(match, linkTrailingPunct)
		if trimmed == "" {
			continue
		}
		start := utf8.RuneCountInString(raw[:loc[0]])
		end := start + utf8.RuneCountInString(trimmed)
		if anyCovered(covered, start, end) {
			continue
		}
		links = append(links, collectedLink{start: start, url: trimmed})
		for i := start; i < end; i++ {
			covered[i] = true
		}
	}

	if len(links) == 0 {
		return nil, false
	}
	pure := true
	for i, r := range runes {
		if !covered[i] && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			pure = false
			break
		}
	}

	sort.SliceStable(links, func(i, j int) bool { return links[i].start < links[j].start })
	out := make([]string, len(links))
	for i := range links {
		out[i] = links[i].url
	}
	return out, pure
}

type richURLScan struct {
	urls         []string
	hasOtherText bool
}

func (s *richURLScan) scanPlain(raw string) {
	if raw == "" {
		return
	}
	runes := []rune(raw)
	covered := make([]bool, len(runes))
	for _, loc := range linkPattern.FindAllStringIndex(raw, -1) {
		match := raw[loc[0]:loc[1]]
		trimmed := strings.TrimRight(match, linkTrailingPunct)
		if trimmed == "" {
			continue
		}
		start := utf8.RuneCountInString(raw[:loc[0]])
		end := start + utf8.RuneCountInString(trimmed)
		s.urls = append(s.urls, trimmed)
		for i := start; i < end; i++ {
			covered[i] = true
		}
	}
	if !s.hasOtherText {
		for i, r := range runes {
			if !covered[i] && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
				s.hasOtherText = true
				break
			}
		}
	}
}

func (s *richURLScan) scanRichText(rt *telebot.RichText) {
	if rt == nil {
		return
	}
	switch rt.Kind {
	case telebot.RichTextPlain:
		s.scanPlain(rt.Plain)
	case telebot.RichTextArray:
		for i := range rt.Parts {
			s.scanRichText(&rt.Parts[i])
		}
	default: // RichTextEntity
		switch rt.Type {
		case "text_link":
			if u := strings.TrimSpace(rt.URL); u != "" {
				s.urls = append(s.urls, u)
				return
			}
			s.scanRichText(rt.Text)
		case telebot.RichURL:
			if u := strings.TrimSpace(rt.URL); u != "" {
				s.urls = append(s.urls, u)
				return
			}
			if rt.Text != nil {
				if u := strings.TrimSpace(rt.Text.String()); u != "" {
					s.urls = append(s.urls, u)
					return
				}
			}
		case telebot.RichCustomEmoji:
			s.scanPlain(rt.AlternativeText)
		case telebot.RichMathematicalExpression:
			s.scanPlain(rt.Expression)
		case telebot.RichAnchor:
			// 锚点没有可见文本。
		default:
			s.scanRichText(rt.Text)
		}
	}
}

func (s *richURLScan) scanBlocks(blocks []telebot.RichBlock) {
	for i := range blocks {
		block := &blocks[i]
		switch block.Type {
		case telebot.RichBlockDivider, telebot.RichBlockAnchor:
			continue
		case telebot.RichBlockMath:
			s.scanPlain(block.Expression)
			continue
		case telebot.RichBlockList:
			for _, item := range block.Items {
				s.scanBlocks(item.Blocks)
			}
			continue
		case telebot.RichBlockTable:
			for _, row := range block.Cells {
				for _, cell := range row {
					s.scanRichText(cell.Text)
				}
			}
			s.scanRichText(block.TableCaption)
			continue
		}
		s.scanRichText(block.Text)
		s.scanRichText(block.Summary)
		s.scanBlocks(block.Blocks)
		if block.Caption != nil {
			s.scanRichText(&block.Caption.Text)
			s.scanRichText(block.Caption.Credit)
		}
		s.scanRichText(block.Credit)
	}
}

func extractRichMessageURLs(rich *telebot.RichMessage) ([]string, bool) {
	if rich == nil {
		return nil, false
	}
	scan := &richURLScan{}
	scan.scanBlocks(rich.Blocks)
	if len(scan.urls) == 0 {
		return nil, false
	}
	return scan.urls, !scan.hasOtherText
}

func isPureLinkMessage(msg *telebot.Message) bool {
	_, ok := messageLinkURLs(msg)
	return ok
}

type collectedLink struct {
	start int
	url   string
}

// utf16UnitToRuneIndex 把 UTF-16 码元偏移映射到 rune 下标。
// 实体 Offset/Length 以 UTF-16 计数，emoji 等非 BMP 字符占两个码元。
func utf16UnitToRuneIndex(runes []rune) []int {
	units := 0
	for _, r := range runes {
		if r > 0xFFFF {
			units += 2
		} else {
			units++
		}
	}
	mapping := make([]int, units+1)
	unitIndex, runeIndex := 0, 0
	for _, r := range runes {
		mapping[unitIndex] = runeIndex
		if r > 0xFFFF {
			mapping[unitIndex+1] = runeIndex
			unitIndex += 2
		} else {
			unitIndex++
		}
		runeIndex++
	}
	mapping[unitIndex] = len(runes)
	return mapping
}

func entityRuneRange(entity telebot.MessageEntity, runeCount int, unitToRune []int) (int, int) {
	if entity.Offset < 0 || entity.Length <= 0 || entity.Offset >= len(unitToRune)-1 {
		return 0, 0
	}
	endUnit := entity.Offset + entity.Length
	if endUnit > len(unitToRune)-1 {
		endUnit = len(unitToRune) - 1
	}
	start := unitToRune[entity.Offset]
	end := unitToRune[endUnit]
	if start < 0 {
		start = 0
	}
	if end > runeCount {
		end = runeCount
	}
	return start, end
}

func anyCovered(covered []bool, start, end int) bool {
	if start < 0 {
		start = 0
	}
	if end > len(covered) {
		end = len(covered)
	}
	for i := start; i < end; i++ {
		if covered[i] {
			return true
		}
	}
	return false
}

// canonicalLink 复用 textnorm.CanonicalizeURL 对链接做规范化：
// 小写 scheme/host、去掉默认端口、清理追踪参数、排序 query、保留 SPA 路由 fragment、
// 统一主流平台分享链接（X/Twitter、YouTube、Bilibili）。
// 没有 scheme 的 EntityURL（如 Example.COM/a/?utm_source=1）先临时补 https://
// 完成规范化后再剥离该前缀，确保不会与显式带 scheme 的链接混淆。
func canonicalLink(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.Contains(s, "://") {
		if canonical, ok := textnorm.CanonicalizeURL(s); ok {
			return canonical
		}
		return s
	}
	if canonical, ok := textnorm.CanonicalizeURL("https://" + s); ok {
		return strings.TrimPrefix(canonical, "https://")
	}
	return s
}

// linkContentKey 生成链接内容键。多个链接按消息中的出现顺序用换行连接，
// 不排序、不去重：顺序不同或重复次数不同都会得到不同键。
// URL 先做 canonicalLink 的最小规范化，再对连接结果做 HMAC-SHA256，
// 数据库只保存键，不保存链接原文。
func linkContentKey(secret string, urls []string) string {
	parts := make([]string, len(urls))
	for i, url := range urls {
		parts[i] = canonicalLink(url)
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(strings.Join(parts, "\n")))
	return linkContentKeyPrefix + hex.EncodeToString(mac.Sum(nil))
}
