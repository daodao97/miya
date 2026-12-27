package bot

import (
	"math/rand"
	"reflect"
	"strings"
	"testing"
)

// TestChannelFormRoundTripAndCSVInvariants proves that the shared desktop/mobile
// ChannelForm preserves all channel fields on edit round-trips, defaults empty
// session modes to SessionModeAuto, never leaks prior tokens, and parses both
// ASCII and fullwidth Chinese commas without empty entries.
func TestChannelFormRoundTripAndCSVInvariants(t *testing.T) {
	rng := rand.New(rand.NewSource(20261208))
	kinds := []string{ChannelKindTelegram, ChannelKindSlack, ChannelKindWebot}
	modes := []string{"", SessionModeAuto, SessionModeShared, SessionModePerChat}
	seps := []string{",", ", ", "，", " ， ", ",,", "， , "}
	tokens := []string{"chat-1", "12345@chatroom", "Ops Group", "U01234567", "wxid_abc"}

	for i := 0; i < 100; i++ {
		var chats, users []string
		for j := 0; j < rng.Intn(4); j++ {
			chats = append(chats, tokens[rng.Intn(len(tokens))])
		}
		for j := 0; j < rng.Intn(4); j++ {
			users = append(users, tokens[rng.Intn(len(tokens))])
		}
		ch := ChannelStatus{
			ID:           "ch-1",
			Kind:         kinds[rng.Intn(len(kinds))],
			Label:        "My Channel",
			BaseURL:      "http://127.0.0.1:5081",
			Enabled:      rng.Intn(2) == 0,
			AllowedChats: chats,
			AllowedUsers: users,
			Access:       DefaultChannelAccess,
			SessionMode:  modes[rng.Intn(len(modes))],
		}

		// Start with dirty secrets to ensure StartEditChannel / StartAddChannel scrub them.
		f := ChannelForm{
			ChanBotToken: "secret-bot-token",
			ChanAppToken: "secret-app-token",
		}
		f.StartEditChannel(ch)
		if !f.ChannelEditing || f.ChanBotToken != "" || f.ChanAppToken != "" {
			t.Fatalf("StartEditChannel failed to enter edit mode or scrub secrets: %+v", f)
		}
		wantMode := ch.SessionMode
		if wantMode == "" {
			wantMode = SessionModeAuto
		}
		if f.ChanSessionMode != wantMode {
			t.Fatalf("session mode = %q, want %q", f.ChanSessionMode, wantMode)
		}

		// Also inject fullwidth commas and extra whitespace into ChanChats/ChanUsers.
		sep := seps[rng.Intn(len(seps))]
		f.ChanChats = " " + strings.Join(chats, sep) + " "
		f.ChanUsers = sep + strings.Join(users, sep) + sep

		in := f.ChannelSaveInput("bot-42")
		if in.BotID != "bot-42" || in.ChannelID != ch.ID || in.Kind != ch.Kind ||
			in.Label != ch.Label || in.BaseURL != ch.BaseURL || in.Enabled != ch.Enabled ||
			in.SessionMode != wantMode {
			t.Fatalf("ChannelSaveInput mismatch: got %+v, want from %+v", in, ch)
		}
		if !reflect.DeepEqual(in.AllowedChats, chats) {
			t.Fatalf("AllowedChats = %#v, want %#v", in.AllowedChats, chats)
		}
		if !reflect.DeepEqual(in.AllowedUsers, users) {
			t.Fatalf("AllowedUsers = %#v, want %#v", in.AllowedUsers, users)
		}

		// StartAddChannel must reset all fields cleanly.
		f.StartAddChannel()
		if !f.ChannelEditing || f.ChanID != "" || f.ChanKind != ChannelKindTelegram ||
			!f.ChanEnabled || f.ChanBotToken != "" || f.ChanAppToken != "" ||
			f.ChanSessionMode != SessionModeAuto {
			t.Fatalf("StartAddChannel left dirty state: %+v", f)
		}
	}
}
