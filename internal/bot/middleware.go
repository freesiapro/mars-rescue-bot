package bot

import (
	"time"

	"gopkg.in/telebot.v4"
	"mars-rescue-bot/internal/models"
	"mars-rescue-bot/internal/policy"
)

// One detection is local to one update, including all delivery attempts.
type detection struct {
	msg      *telebot.Message
	traceID  string
	reply    func(string) error
	settings *models.ChatSettings
	content  MessageContent
	event    *duplicateEvent
}

type detectionHandler func(*detection) (policy.Decision, error)

// A non-empty decision stops the chain before its protected operation.
func withExemptions(next detectionHandler, rules ...detectionHandler) detectionHandler {
	return func(d *detection) (policy.Decision, error) {
		for _, rule := range rules {
			decision, err := rule(d)
			if err != nil || decision != "" {
				return decision, err
			}
		}
		return next(d)
	}
}

func checkSource(d *detection) (policy.Decision, error) {
	return sourceDecision(d.msg), nil
}

func sourceDecision(msg *telebot.Message) policy.Decision {
	switch {
	case msg == nil:
		return DecisionNoMessage
	case msg.Chat == nil:
		return DecisionNoChat
	case msg.Chat.Type == telebot.ChatPrivate:
		return DecisionPrivateChat
	case msg.Sender == nil:
		return DecisionNoSender
	case msg.Sender.IsBot:
		return DecisionBotIgnored
	default:
		return ""
	}
}

func (p *Processor) checkChat(d *detection) (policy.Decision, error) {
	msg := d.msg
	p.names.Observe(msg.Sender)
	settings, err := p.repo.GetChatSettings(msg.Chat.ID)
	if err != nil {
		return DecisionProcessingError, err
	}
	if !settings.Enabled {
		return DecisionDisabledChat, nil
	}
	ignored, err := p.repo.IsIgnored(msg.Chat.ID, msg.Sender.ID)
	if err != nil {
		return DecisionProcessingError, err
	}
	if ignored {
		return DecisionIgnoredUser, nil
	}
	d.settings = settings
	return "", nil
}

func (p *Processor) checkContent(d *detection) (policy.Decision, error) {
	content, err := InspectContent(p.repo, d.msg.Chat.ID, d.msg, p.dedupSecret, p.names)
	if err != nil {
		return DecisionProcessingError, err
	}
	d.content = content
	if content.SkipDecision != "" {
		return policy.Decision(content.SkipDecision), nil
	}
	if content.Key == "" {
		return policy.Decision(fallbackDecision(d.msg)), nil
	}
	return "", nil
}

func (p *Processor) checkAlbum(d *detection) (policy.Decision, error) {
	if p.albums.Seen(d.msg.Chat.ID, d.msg.AlbumID) {
		return DecisionAlbumAlertSuppressed, nil
	}
	return "", nil
}

func (p *Processor) checkCooldown(d *detection) (policy.Decision, error) {
	if !p.cooldown.Allow(d.msg.Chat.ID, time.Duration(d.settings.CooldownSeconds)*time.Second) {
		return DecisionCooldownSuppressed, nil
	}
	return "", nil
}
