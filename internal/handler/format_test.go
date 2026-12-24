package handler

import (
	"encoding/json"
	"encoding/xml"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"gopkg.in/telebot.v4"
	"mars-rescue-bot/internal/bot"
	"mars-rescue-bot/internal/models"
)

// Capture outgoing Bot API requests without connecting to Telegram.
type messageTransport struct {
	requests []map[string]string
	methods  []string
}

func (tr *messageTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	defer req.Body.Close()
	var params map[string]string
	if err := json.NewDecoder(req.Body).Decode(&params); err != nil {
		return nil, err
	}
	tr.requests = append(tr.requests, params)
	tr.methods = append(tr.methods, req.URL.Path)
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(`{"ok":true,"result":{"message_id":42}}`)),
	}, nil
}

func captureMessages(t *testing.T) (*telebot.Bot, *messageTransport) {
	t.Helper()
	tr := &messageTransport{}
	client, err := telebot.NewBot(telebot.Settings{
		Token: "123456:TEST", Offline: true, Client: &http.Client{Transport: tr},
	})
	if err != nil {
		t.Fatal(err)
	}
	return client, tr
}

func entityTexts(t *testing.T, payload map[string]string, kind telebot.EntityType) []string {
	t.Helper()
	var entities telebot.Entities
	if err := json.Unmarshal([]byte(payload["entities"]), &entities); err != nil || payload["parse_mode"] != "" {
		t.Fatalf("expected explicit entities, got %v: %v", payload, err)
	}
	var matches []string
	units := utf16.Encode([]rune(payload["text"]))
	previousEnd := 0
	for _, entity := range entities {
		end := entity.Offset + entity.Length
		if entity.Offset < previousEnd || entity.Length <= 0 || end > len(units) {
			t.Fatalf("invalid entity %+v in %q", entity, payload["text"])
		}
		previousEnd = end
		text := string(utf16.Decode(units[entity.Offset:end]))
		if strings.ContainsRune(text, '\uFFFD') {
			t.Fatalf("split surrogate in %q", text)
		}
		if entity.Type == kind {
			matches = append(matches, text)
		}
	}
	return matches
}

func TestTwoLineAlertAndLookup(t *testing.T) {
	h, r, _ := setupHYW(t)
	p := bot.NewProcessor(r, hywTestSecret, h.names, time.UTC)
	client, tr := captureMessages(t)
	first := hywTextMessage(hywTestChatID, 1, "a repeated message in our chat", 10)
	second := hywTextMessage(hywTestChatID, 2, first.Text, 20)
	first.Sender.FirstName = "🍵 <Tea>\n& Co"
	second.Sender.FirstName = "Bob\r\n</a>"
	for _, msg := range []*telebot.Message{first, second} {
		if err := p.Handle(client.NewContext(telebot.Update{Message: msg})); err != nil {
			t.Fatal(err)
		}
	}
	if len(tr.requests) != 1 {
		t.Fatalf("expected one alert, got %v", tr.requests)
	}
	alert := tr.requests[0]
	if alert["parse_mode"] != "HTML" || alert["disable_web_page_preview"] != "true" || alert["reply_to_message_id"] != "20" {
		t.Fatalf("alert options: %v", alert)
	}
	lines := strings.Split(alert["text"], "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], `<a href="tg://user?id=2">Bob &lt;/a&gt;</a>`) ||
		!strings.Contains(lines[1], "该内容由 <b>🍵 &lt;Tea&gt; &amp; Co</b> 于 <code>") ||
		!strings.HasSuffix(lines[1], `</code> 首发 · <a href="https://t.me/c/9876543210/10">定位原消息</a>`) {
		t.Fatalf("unexpected alert: %q", lines)
	}

	query := hywCommandMessage(hywTestChatID, second)
	if err := h.handleHYW(client.NewContext(telebot.Update{Message: query})); err != nil {
		t.Fatal(err)
	}
	if len(tr.requests) != 2 {
		t.Fatalf("expected a single lookup reply, got %v", tr.requests)
	}
	result := tr.requests[1]
	if result["reply_to_message_id"] != "20" || result["allow_sending_without_reply"] != "true" ||
		!strings.HasPrefix(result["text"], "📒 查询结果：已记录\n此次已发送提醒。\n\n累计出现：") {
		t.Fatalf("unexpected lookup: %v", result)
	}
	if got := entityTexts(t, result, telebot.EntityBold); !slices.Equal(got, []string{"📒 查询结果：已记录", "2 次"}) {
		t.Errorf("lookup highlights: %q", got)
	}
}

func TestLatestChangelogStaysExpanded(t *testing.T) {
	client, tr := captureMessages(t)
	msg := hywTextMessage(hywTestChatID, 1, "/changelog", 10)
	if err := (&CommandHandler{}).handleChangelog(client.NewContext(telebot.Update{Message: msg})); err != nil {
		t.Fatal(err)
	}
	if len(tr.requests) != 1 {
		t.Fatalf("expected a single update, got %v", tr.requests)
	}
	page := tr.richMessage(t, 0, "10").HTML
	if strings.Contains(page, "<details>") || !strings.Contains(page, "<h4>"+changelogEntries[0].Date+" · "+changelogEntries[0].Title+"</h4>") ||
		!strings.Contains(page, "<code>/changelog 3</code>") {
		t.Errorf("unexpected latest release: %s", page)
	}
}

func TestChangelogHistory(t *testing.T) {
	client, tr := captureMessages(t)
	msg := hywTextMessage(hywTestChatID, 1, "/changelog 99", 10)
	msg.Payload = "99"
	if err := (&CommandHandler{}).handleChangelog(client.NewContext(telebot.Update{Message: msg})); err != nil {
		t.Fatal(err)
	}
	page := tr.richMessage(t, 0, "10").HTML
	if !strings.Contains(page, "单次最多展示 10 条") || strings.Count(page, "<details>") != MaxChangelogN-1 ||
		strings.Contains(page, changelogEntries[MaxChangelogN].Title) {
		t.Fatalf("incorrect capped history: %s", page)
	}
	position := requireOrderedText(t, page, 0, changelogEntries[0].Title)
	for _, entry := range changelogEntries[1:MaxChangelogN] {
		position = requireOrderedText(t, page, position, "<details><summary>"+entry.Date+" · "+entry.Title+"</summary><ul>")
		position = requireOrderedText(t, page, position, "</ul></details>")
	}
	if !strings.Contains(page, "<b>改进 URL 识别与规范化</b>") || !strings.Contains(page, "<code>/mars_me</code>") {
		t.Error("missing formatting in earlier releases")
	}
}

func TestChangelogFormattingAcrossChunks(t *testing.T) {
	original := changelogEntries
	t.Cleanup(func() { changelogEntries = original })
	changelogEntries = []ChangelogEntry{
		{Date: "2026-12-02", Title: "📡 信号", Bullets: []string{"<A&B>", strings.Repeat("🛰信号", 2200)}},
		{Date: "2026-12-01", Title: "🍵 回声", Bullets: []string{"第一条", "第二条", "第三条", "第四条"}},
	}
	client, tr := captureMessages(t)
	msg := hywTextMessage(hywTestChatID, 1, "/changelog 2", 10)
	msg.Payload = "2"
	if err := (&CommandHandler{}).handleChangelog(client.NewContext(telebot.Update{Message: msg})); err != nil {
		t.Fatal(err)
	}
	if len(tr.requests) < 2 {
		t.Fatalf("expected continuation, got %v", tr.requests)
	}
	var pages strings.Builder
	for i := range tr.requests {
		replyID := ""
		if i == 0 {
			replyID = "10"
		}
		rich := tr.richMessage(t, i, replyID)
		var root struct{}
		if err := xml.Unmarshal([]byte("<root>"+rich.HTML+"</root>"), &root); err != nil {
			t.Fatalf("chunk %d has broken tags: %v", i, err)
		}
		if i > 0 && !strings.HasPrefix(rich.HTML, "<h3>（续）</h3>") {
			t.Fatalf("missing continuation header in chunk %d", i)
		}
		pages.WriteString(rich.HTML)
	}
	all := pages.String()
	for _, want := range []string{"📣 更新日志（最近 2 条）", "2026-12-02 · 📡 信号", "<li>&lt;A&amp;B&gt;</li>",
		"<details><summary>2026-12-01 · 🍵 回声</summary>", "<li>第四条</li></ul></details>"} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q in rich history", want)
		}
	}
	if strings.Count(all, "🛰") != 2200 || strings.ContainsRune(all, '\uFFFD') {
		t.Error("oversized record lost or split a character")
	}
}

func TestCommandExamples(t *testing.T) {
	client, tr := captureMessages(t)
	msg := hywTextMessage(hywTestChatID, 1, "/mars_rank year", 10)
	msg.Payload = "year"
	if err := (&CommandHandler{}).handleRank(client.NewContext(telebot.Update{Message: msg})); err != nil {
		t.Fatal(err)
	}
	got := entityTexts(t, tr.requests[0], telebot.EntityCode)
	if !slices.Equal(got, []string{"/mars_rank week", "/mars_rank month", "/mars_rank all"}) {
		t.Errorf("copyable examples: %q", got)
	}
}

func TestLongIgnoreList(t *testing.T) {
	users := make([]models.ChatIgnoredUser, ignoreListLimit+1)
	for i := range users {
		users[i].UserID = 1000 + int64(i)
	}
	got := formatIgnoreList(users)
	if !strings.Contains(got, "共 101 人") || !strings.Contains(got, "仅展示前 100 人") ||
		!strings.Contains(got, "<details><summary>查看成员 ID</summary><ol><li><code>1000</code>") ||
		strings.Count(got, "<li><code>") != 100 || !strings.HasSuffix(got, "<code>1099</code></li></ol></details>") {
		t.Errorf("unexpected ignore list: %s", got)
	}
}

func TestHelpAndPrivacyKeepEssentialsVisible(t *testing.T) {
	h := &CommandHandler{retentionDays: 90}
	client, tr := captureMessages(t)
	msg := hywTextMessage(hywTestChatID, 1, "/start", 10)
	ctx := client.NewContext(telebot.Update{Message: msg})
	if err := h.handleStart(ctx); err != nil {
		t.Fatal(err)
	}
	if err := h.handlePrivacy(ctx); err != nil {
		t.Fatal(err)
	}
	if len(tr.requests) != 2 {
		t.Fatalf("expected help and privacy, got %v", tr.requests)
	}
	pages := make([]string, len(tr.requests))
	for i, payload := range tr.requests {
		pages[i] = tr.richMessage(t, i, "10").HTML
		wantSections := []int{3, 2}[i]
		if !strings.HasPrefix(pages[i], "<h2>") || !strings.Contains(pages[i], "<h3>") ||
			strings.Count(pages[i], "<details><summary>") != wantSections ||
			strings.Count(pages[i], "</details>") != wantSections || utf16CodeUnits(pages[i]) > 4000 {
			t.Fatalf("unexpected help formatting: %v", payload)
		}
	}
	help, rules, _ := strings.Cut(pages[0], "<details>")
	for _, command := range []string{"/hyw", "/mars_me", "/mars_rank", "/mars_privacy", "/changelog"} {
		if !strings.Contains(help, command) {
			t.Errorf("missing visible command %s", command)
		}
	}
	if !strings.Contains(rules, "/mars_status") || !strings.Contains(rules, "首次出现只记录") {
		t.Errorf("missing rules or admin commands in %q", rules)
	}
	summary, _, _ := strings.Cut(pages[1], "<details>")
	if !strings.Contains(summary, "<mark>90 天</mark>") || !strings.Contains(summary, "不保存原文或原始链接") {
		t.Errorf("missing privacy summary in %q", summary)
	}
}

func (tr *messageTransport) richMessage(t *testing.T, index int, replyID string) telebot.InputRichMessage {
	t.Helper()
	if index >= len(tr.requests) {
		t.Fatalf("missing rich message %d", index)
	}
	payload := tr.requests[index]
	if !strings.HasSuffix(tr.methods[index], "/sendRichMessage") || payload["reply_to_message_id"] != replyID ||
		payload["parse_mode"] != "" || payload["entities"] != "" || payload["text"] != "" {
		t.Fatalf("unexpected rich reply: %s %v", tr.methods[index], payload)
	}
	var rich telebot.InputRichMessage
	if err := json.Unmarshal([]byte(payload["rich_message"]), &rich); err != nil || rich.HTML == "" {
		t.Fatalf("invalid rich reply: %v, %v", payload, err)
	}
	return rich
}

func TestRichStatsKeepMemberNamesLiteral(t *testing.T) {
	h, r, _ := setupHYW(t)
	first := hywTextMessage(hywTestChatID, 1, "a repeated message in our chat", 10)
	second := hywTextMessage(hywTestChatID, 2, first.Text, 20)
	seedHYWMessage(t, r, first, 0)
	seedHYWMessage(t, r, second, 0)
	second.Sender.FirstName = "@other <mark>example.org</mark>"
	h.names.Observe(second.Sender)
	client, tr := captureMessages(t)
	msg := hywTextMessage(hywTestChatID, 2, "/mars_rank all", 30)
	msg.Chat.Title = "A & B"
	msg.Payload = "all"
	if err := h.handleRank(client.NewContext(telebot.Update{Message: msg})); err != nil {
		t.Fatal(err)
	}
	rank := tr.richMessage(t, 0, "30")
	if !rank.SkipEntityDetection || !strings.Contains(rank.HTML, "A &amp; B") ||
		!strings.Contains(rank.HTML, "@other &lt;mark&gt;example.org&lt;/mark&gt;") ||
		!strings.Contains(rank.HTML, `<td align="right"><mark>1 次</mark></td>`) {
		t.Fatalf("unexpected ranking: %+v", rank)
	}
	msg = hywTextMessage(hywTestChatID, 2, "/mars_me", 31)
	if err := h.handleMe(client.NewContext(telebot.Update{Message: msg})); err != nil {
		t.Fatal(err)
	}
	stats := tr.richMessage(t, 1, "31")
	if !strings.Contains(stats.HTML, "<mark>") || !strings.Contains(stats.HTML, "累计 <b>1 次</b>") ||
		!strings.Contains(stats.HTML, "<footer>最近一次") {
		t.Fatalf("unexpected stats: %s", stats.HTML)
	}
}
