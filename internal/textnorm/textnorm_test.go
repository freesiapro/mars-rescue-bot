package textnorm

import "testing"

func TestNormalizeFoldsWidthCaseAndWhitespace(t *testing.T) {
	got := Normalize("  Ｈｅｌｌｏ，" + string(rune(0x200B)) + "  ＭＡＲＳ！  ")
	want := "hello mars"
	if got != want {
		t.Errorf("Normalize() = %q, want %q", got, want)
	}
}

func TestNormalizeRemovesPunctuationButKeepsLetters(t *testing.T) {
	got := Normalize("你好，世界！ Hello, world...")
	want := "你好世界 hello world"
	if got != want {
		t.Errorf("Normalize() = %q, want %q", got, want)
	}
}

func TestNormalizeCanonicalizesURLs(t *testing.T) {
	got := Normalize("look https://Example.COM:443/a/b/?utm_source=x&id=1&fbclid=y#frag ok")
	want := "look https://example.com/a/b?id=1 ok"
	if got != want {
		t.Errorf("Normalize() = %q, want %q", got, want)
	}
}

func TestNormalizePreservesURLPathCase(t *testing.T) {
	got := Normalize("https://Example.com/A/B")
	want := "https://example.com/A/B"
	if got != want {
		t.Errorf("Normalize() = %q, want %q", got, want)
	}
}

func TestNormalizeDropsDefaultPortAndTrailingPunctuation(t *testing.T) {
	got := Normalize("see http://example.com:80/x, thanks")
	want := "see http://example.com/x thanks"
	if got != want {
		t.Errorf("Normalize() = %q, want %q", got, want)
	}
}

func TestNormalizeSortsQueryAndDropsTrackingParams(t *testing.T) {
	got := Normalize("https://example.com/?b=2&utm_medium=social&a=1")
	want := "https://example.com?a=1&b=2"
	if got != want {
		t.Errorf("Normalize() = %q, want %q", got, want)
	}
}

func TestNormalizeHidesDifferenceInTrackingParams(t *testing.T) {
	a := Normalize("请看这个 https://example.com/post?utm_source=a")
	b := Normalize("请看这个 https://example.com/post?utm_source=b")
	if a != b {
		t.Errorf("tracking params changed key: %q != %q", a, b)
	}
}

func TestNormalizeURLFollowedByChinesePunctuationAndText(t *testing.T) {
	raw := "https://example.com/a，这篇文章太离谱了大家快看！"
	got := Normalize(raw)
	want := "https://example.com/a 这篇文章太离谱了大家快看"
	if got != want {
		t.Errorf("Normalize(%q) = %q, want %q", raw, got, want)
	}
	if score := ContentScore(got); score != 12 {
		t.Errorf("ContentScore(%q) = %d, want 12", got, score)
	}
}

func TestCanonicalizeURLPlatformsAndSPAFragments(t *testing.T) {
	tests := []struct {
		name string
		a    string
		b    string
		same bool
	}{
		{
			name: "twitter mirrors and tracking params",
			a:    "https://twitter.com/OpenAI/status/1234567890?s=20&t=abc",
			b:    "https://fxtwitter.com/openai/status/1234567890",
			same: true,
		},
		{
			name: "vxtwitter statuses variant",
			a:    "https://vxtwitter.com/SomeUser/statuses/9876543210?s=46",
			b:    "https://fixupx.com/someuser/status/9876543210",
			same: true,
		},
		{
			name: "youtube short and long links",
			a:    "https://youtu.be/dQw4w9WgXcQ?si=track123",
			b:    "https://www.youtube.com/watch?v=dQw4w9WgXcQ&feature=shared",
			same: true,
		},
		{
			name: "youtube timestamp preserved",
			a:    "https://youtu.be/dQw4w9WgXcQ?t=42&si=track1",
			b:    "https://m.youtube.com/watch?v=dQw4w9WgXcQ&t=42",
			same: true,
		},
		{
			name: "youtube different videos stay distinct",
			a:    "https://youtu.be/dQw4w9WgXcQ",
			b:    "https://www.youtube.com/watch?v=otherVideo1",
			same: false,
		},
		{
			name: "bilibili share params stripped",
			a:    "https://m.bilibili.com/video/BV1xx411c7mD?spm_id_from=333.337&vd_source=abc&p=2",
			b:    "https://www.bilibili.com/video/BV1xx411c7mD?p=2",
			same: true,
		},
		{
			name: "bilibili page param preserved",
			a:    "https://www.bilibili.com/video/BV1xx411c7mD?p=1",
			b:    "https://www.bilibili.com/video/BV1xx411c7mD?p=2",
			same: false,
		},
		{
			name: "spa hash route preserved",
			a:    "https://example.com/#/page1",
			b:    "https://example.com/#/page2",
			same: false,
		},
		{
			name: "normal anchor fragment stripped",
			a:    "https://example.com/docs#intro",
			b:    "https://example.com/docs#:~:text=highlight",
			same: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ca, okA := CanonicalizeURL(tt.a)
			cb, okB := CanonicalizeURL(tt.b)
			if !okA || !okB {
				t.Fatalf("CanonicalizeURL failed: %q (%v), %q (%v)", tt.a, okA, tt.b, okB)
			}
			if (ca == cb) != tt.same {
				t.Errorf("CanonicalizeURL(%q)=%q vs CanonicalizeURL(%q)=%q, same=%v, want %v",
					tt.a, ca, tt.b, cb, ca == cb, tt.same)
			}
		})
	}
}

func TestIsRepeatedSpam(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  bool
	}{
		{"single rune", "哈哈哈哈哈哈哈哈哈哈", true},
		{"spaced digits", "6 6 6 6 6", true},
		{"spaced plus one", "+1 +1 +1 +1 +1", true},
		{"spaced single rune runs", "哈哈哈 哈哈哈 哈哈哈 哈", true},
		{"repeated word ha", "ha ha ha ha ha", true},
		{"repeated chinese word", "收到 收到 收到 收到 收到", true},
		{"compact 2-char unit", "笑死笑死笑死笑死笑死", true},
		{"compact latin 2-char unit", "hahahahaha", true},
		{"normal chinese sentence", "这个方案还需要再讨论", false},
		{"normal english sentence", "please review this pull request", false},
		{"two distinct words repeated once", "hello world", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			norm := Normalize(tt.input)
			if got := IsRepeatedSpam(norm); got != tt.want {
				t.Errorf("IsRepeatedSpam(%q -> %q) = %v, want %v", tt.input, norm, got, tt.want)
			}
		})
	}
}

func TestContentScore(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  int
	}{
		{"four latin words", "one two three four", 8},
		{"five latin words", "one two three four five", 10},
		{"four single-letter words", "i a m ok", 8},
		{"five single-letter words", "i a m ok go", 10},
		{"four numbers", "100 250 300 400", 8},
		{"five numbers", "100 250 300 400 500", 10},
		{"nine cjk", "一二三四五六七八九", 9},
		{"ten cjk", "一二三四五六七八九十", 10},
		{"nine cjk sentence", "这个方案还要再讨论", 9},
		{"ten cjk sentence", "这个方案还需要再讨论", 10},
		{"mixed reaches ten", "明天 meeting 改到下午三点", 10},
		{"mixed below ten", "看下 documentation 谢谢", 6},
		{"price with four words", "100 usd per month", 8},
		{"pure url", "https://example.com/a/b", 0},
		{"url with one cjk", "看 https://example.com/a/b", 1},
		{"url with enough cjk", "请看这个内容真的很有意思 https://example.com/a/b", 12},
		{"emoji only", "👍👍👍👍", 0},
		{"punctuation only", "！！！？？", 0},
		{"short cyrillic", "привет мир", 9},
		{"long cyrillic", "привет мир как", 12},
		{"short arabic", "مرحبا", 5},
		{"long arabic", "مرحبا بالعالم", 12},
		{"latin and cyrillic", "hello привет", 8},
		{"latin words and cyrillic", "hello hello привет", 10},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ContentScore(tt.input); got != tt.want {
				t.Errorf("ContentScore(%q) = %d, want %d", tt.input, got, tt.want)
			}
			if got, want := HasEnoughContent(tt.input), tt.want >= DefaultMinScore; got != want {
				t.Errorf("HasEnoughContent(%q) = %v, want %v", tt.input, got, want)
			}
		})
	}
}
