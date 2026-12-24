package handler

import (
	"strings"
	"unicode/utf16"

	"gopkg.in/telebot.v4"
)

// Telegram measures entity offsets and lengths in UTF-16 code units.
func utf16CodeUnits(s string) int {
	total := 0
	for _, r := range s {
		total += utf16.RuneLen(r)
	}
	return total
}

type formattedText struct {
	text     string
	entities telebot.Entities
}

func (m *formattedText) add(text string, style telebot.EntityType) {
	if text == "" {
		return
	}
	if style != "" {
		m.entities = append(m.entities, telebot.MessageEntity{
			Type:   style,
			Offset: utf16CodeUnits(m.text),
			Length: utf16CodeUnits(text),
		})
	}
	m.text += text
}

func replyUsage(c telebot.Context, err error) error {
	hint, examples, _ := strings.Cut(err.Error(), "\n")
	var msg formattedText
	msg.add(hint, "")
	for example := range strings.SplitSeq(examples, "\n") {
		if example != "" {
			msg.add("\n", "")
			msg.add(example, telebot.EntityCode)
		}
	}
	return c.Reply(msg.text, &telebot.SendOptions{Entities: msg.entities})
}
