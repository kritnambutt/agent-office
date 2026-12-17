package office

// ⚙️ Settings' team notifications: the office's Slack / Discord webhook (internal/webhook), pinged
// when a worker needs input or finishes (src/server/ws/handlers/settings.ts).

import (
	"github.com/kritnambutt/agent-office/internal/push"
	"log"
	"path/filepath"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/webhook"
)

func init() {
	handle(map[string]handler{
		"notify.webhook": notifyWebhook,
		"notify.test":    notifyTest,
	})
}

type notifyMsg struct {
	T     string               `json:"t"`
	State protocol.NotifyState `json:"state"`
}

func (o *Office) openWebhook() {
	// Web push to the phones that turned notifications on in /lite: the same moments the webhook posts.
	o.push = push.Open(o.cfg.DataDir)
	o.webhook = webhook.Open(o.cfg.DataDir, func(state protocol.NotifyState) {
		o.mu.Lock()
		defer o.mu.Unlock()
		o.broadcast(notifyMsg{"notify", state}, "", false)
	})
	if o.cfg.Webhook != nil {
		if why := o.webhook.Set(*o.cfg.Webhook, "the command line"); why != "" {
			log.Printf("agent-office: --webhook: %s", why)
		}
	}
}

// officeName is what the office is called where there's no floor to name: its project's folder.
func (o *Office) officeName() string {
	if o.cfg.Project != "" {
		return filepath.Base(o.cfg.Project)
	}
	return "the office"
}

func notifyWebhook(o *Office, c *Client, msg Msg) {
	who := c.peer.Name
	link := jsTrim(str(msg["url"], 4096))
	if why := o.webhook.Set(link, who); why != "" {
		o.warn(c, why)
		return
	}
	o.broadcast(notifyMsg{"notify", o.webhook.State()}, "", false)
	if link != "" {
		o.toastAll("📣 "+who+" set up team notifications", "info")
	} else {
		o.toastAll(who+" turned off team notifications", "info")
	}
}

func notifyTest(o *Office, c *Client, _ Msg) {
	who, project := c.peer.Name, o.officeName()
	go func() {
		why := o.webhook.Test(who, project)
		o.mu.Lock()
		defer o.mu.Unlock()
		if why != "" {
			o.sendTo(c, toast{"toast", why, "warn"})
		} else {
			o.sendTo(c, toast{"toast", "📣 Sent a test message", "info"})
		}
	}()
}
