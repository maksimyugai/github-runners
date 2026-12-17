package alert

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTelegram(t *testing.T) {
	var path string
	var body map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&body)
	}))
	defer srv.Close()
	if err := telegram(srv.URL, "1:secret", "-42")(context.Background(), "hello"); err != nil {
		t.Fatal(err)
	}
	if path != "/bot1:secret/sendMessage" || body["chat_id"] != "-42" || body["text"] != "github-runners\nhello" {
		t.Errorf("path = %s, body = %v", path, body)
	}
}

func TestTelegramErrorsHideTheToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"description":"Bad Request: chat not found"}`))
	}))
	rejected := telegram(srv.URL, "1:secret", "7")(context.Background(), "x")
	srv.Close()
	for name, err := range map[string]error{
		"rejected":    rejected,
		"unreachable": telegram(srv.URL, "1:secret", "7")(context.Background(), "x"),
		"malformed":   telegram(srv.URL, "1:secret\n", "7")(context.Background(), "x"),
	} {
		if err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if !strings.Contains(rejected.Error(), "chat not found") {
		t.Errorf("err = %v, want Telegram's explanation", rejected)
	}
}
