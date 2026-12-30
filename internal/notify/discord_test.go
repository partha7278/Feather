package notify

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDiscordReceivesAMessageItAccepts(t *testing.T) {
	var got struct {
		Content         string `json:"content"`
		AllowedMentions struct {
			Parse []string `json:"parse"`
		} `json:"allowed_mentions"`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	if err := NewDiscord(" "+server.URL+" ").Send(t.Context(), "@everyone "+strings.Repeat("é", 3000)); err != nil {
		t.Fatal(err)
	}
	if n := len([]rune(got.Content)); n != discordMaxContent {
		t.Errorf("sent %d characters, want %d", n, discordMaxContent)
	}
	if got.AllowedMentions.Parse == nil || len(got.AllowedMentions.Parse) != 0 {
		t.Errorf("mentions are not disabled: %v", got.AllowedMentions.Parse)
	}
}

func TestDiscordIsOffWithoutAURL(t *testing.T) {
	if NewDiscord("  ") != nil {
		t.Error("a blank URL built a client")
	}
}

// The token in the path lets anyone post to the channel.
func TestADiscordErrorDoesNotContainTheToken(t *testing.T) {
	refusing := httptest.NewServer(http.NotFoundHandler())
	defer refusing.Close()
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()

	for _, base := range []string{refusing.URL, closed.URL, "http://bad host"} {
		err := NewDiscord(base+"/api/webhooks/123/SecretToken").Send(t.Context(), "hi")
		if err == nil {
			t.Fatalf("%s: no error", base)
		}
		if strings.Contains(err.Error(), "SecretToken") {
			t.Errorf("the token leaked: %v", err)
		}
	}
}
