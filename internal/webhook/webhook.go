package webhook

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Webhook posts task completion notifications in JSON/Slack, Discord, or Teams format.
type Webhook struct {
	URL    string `json:"url"`
	Format string `json:"format"`
}

var rePR = regexp.MustCompile(`https?://[^\s"'<>]+/(?:pull|pullrequest|merge_requests)/\d+`)

// ExtractPRURLs returns distinct PR links found in text, preserving order.
func ExtractPRURLs(text string) []string {
	var out []string
	for _, u := range rePR.FindAllString(text, -1) {
		if !slices.Contains(out, u) {
			out = append(out, u)
		}
	}
	return out
}

func webhookText(itemNum int64, title, itemURL string, prs []string) string {
	pr := "none"
	if len(prs) > 0 {
		pr = strings.Join(prs, " ")
	}
	return fmt.Sprintf("Task completed: #%d %s\nNightshift: %s\nPR: %s", itemNum, title, itemURL, pr)
}

func (w Webhook) payload(itemNum int64, title, itemURL string, prs []string) any {
	text := webhookText(itemNum, title, itemURL, prs)
	switch strings.ToLower(w.Format) {
	case "discord":
		return map[string]any{"content": text}
	case "teams":
		actions := []map[string]any{{"type": "Action.OpenUrl", "title": "Open in Nightshift", "url": itemURL}}
		for i, p := range prs {
			label := "PR"
			if len(prs) > 1 {
				label = fmt.Sprintf("PR %d", i+1)
			}
			actions = append(actions, map[string]any{"type": "Action.OpenUrl", "title": label, "url": p})
		}
		return map[string]any{
			"type": "message",
			"attachments": []map[string]any{{
				"contentType": "application/vnd.microsoft.card.adaptive",
				"content": map[string]any{
					"$schema": "http://adaptivecards.io/schemas/adaptive-card.json",
					"type":    "AdaptiveCard",
					"version": "1.4",
					"body": []map[string]any{
						{"type": "TextBlock", "text": "Task completed", "weight": "Bolder"},
						{"type": "TextBlock", "text": fmt.Sprintf("#%d %s", itemNum, title), "wrap": true},
					},
					"actions": actions,
				},
			}},
		}
	default:
		if prs == nil {
			prs = []string{}
		}
		return map[string]any{"text": text, "taskId": itemNum, "taskTitle": title, "taskUrl": itemURL, "prs": prs}
	}
}

// Send posts a completion notification if w.URL is set.
func (w Webhook) Send(itemNum int64, title, itemURL string, prs []string) error {
	if strings.TrimSpace(w.URL) == "" {
		return nil
	}
	b, err := json.Marshal(w.payload(itemNum, title, itemURL, prs))
	if err != nil {
		return err
	}
	c := &http.Client{Timeout: 20 * time.Second}
	resp, err := c.Post(w.URL, "application/json", bytes.NewReader(b))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return fmt.Errorf("%d %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return nil
}
