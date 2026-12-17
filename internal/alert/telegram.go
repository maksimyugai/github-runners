package alert

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

const telegramAPI = "https://api.telegram.org"

// Telegram returns a sender for a Telegram chat.
func Telegram(token, chatID string) Sender { return telegram(telegramAPI, token, chatID) }

func telegram(api, token, chatID string) Sender {
	client := &http.Client{Timeout: 15 * time.Second}
	return func(ctx context.Context, text string) error {
		body, err := json.Marshal(map[string]string{"chat_id": chatID, "text": "github-runners\n" + text})
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, api+"/bot"+token+"/sendMessage", bytes.NewReader(body))
		if err != nil {
			return errors.New("telegram: invalid bot token") // The error itself would contain it.
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			// The URL contains the token, so keep only the cause.
			var u *url.Error
			if errors.As(err, &u) {
				err = u.Err
			}
			return fmt.Errorf("telegram: %w", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			var reply struct {
				Description string `json:"description"`
			}
			_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&reply)
			return fmt.Errorf("telegram: %s: %s", resp.Status, reply.Description)
		}
		return nil
	}
}
