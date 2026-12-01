package discord

import (
	"context"
	"strings"
	"testing"
	"time"

	busruntime "github.com/quailyquaily/mistermorph/internal/bus"
	discordbus "github.com/quailyquaily/mistermorph/internal/bus/adapters/discord"
)

func TestDiscordClearCommand(t *testing.T) {
	bus, err := busruntime.StartInproc(busruntime.BootstrapOptions{MaxInFlight: 2, Logger: testLogger, Component: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	replies := make(chan string, 1)
	if err := bus.Subscribe(busruntime.TopicChatMessage, func(_ context.Context, message busruntime.BusMessage) error {
		envelope, err := message.Envelope()
		if err != nil {
			return err
		}
		replies <- envelope.Text
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	resets := 0
	send := func(text string) string {
		t.Helper()
		inbound := discordbus.InboundMessage{ChannelID: "200", UserID: "5", MessageID: text, Text: text}
		handled, replied, err := maybeHandleDiscordCommand(context.Background(), Dependencies{}, bus, nil, "discord:200", inbound, "", nil,
			func(context.Context) error { resets++; return nil })
		if err != nil || !handled || !replied {
			t.Fatalf("%s: handled = %v, replied = %v, error = %v", text, handled, replied, err)
		}
		select {
		case reply := <-replies:
			return reply
		case <-time.After(5 * time.Second):
			t.Fatalf("no reply for %s", text)
			return ""
		}
	}
	for index, text := range []string{"/clear", "/reset"} {
		if reply := send(text); reply != "ok (reset)" || resets != index+1 {
			t.Fatalf("%s: reply = %q, resets = %d", text, reply, resets)
		}
	}
	if help := send("/help"); !strings.Contains(help, "/clear") || strings.Contains(help, "/reset") {
		t.Fatalf("/help = %q, want /clear and not /reset", help)
	}
}
