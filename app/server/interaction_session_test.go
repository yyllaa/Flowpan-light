package server

import (
	"testing"

	"flowpan/app/service"
)

func TestInteractionSessionLockKey(t *testing.T) {
	tests := []struct {
		name string
		msg  service.InteractionInboundMessage
		want string
	}{
		{
			name: "telegram uses chat id",
			msg: service.InteractionInboundMessage{
				Channel: "telegram",
				Sender:  "user-a",
				ChatID:  "chat-a",
			},
			want: "telegram:chat-a",
		},
		{
			name: "telegram falls back to sender",
			msg: service.InteractionInboundMessage{
				Channel: "telegram",
				Sender:  "user-a",
			},
			want: "telegram:user-a",
		},
		{
			name: "wecom uses sender",
			msg: service.InteractionInboundMessage{
				Channel: "wecom",
				Sender:  "alice",
			},
			want: "wecom:alice",
		},
		{
			name: "unknown channel stays stable",
			msg: service.InteractionInboundMessage{
				Channel: "custom",
				Sender:  "sender-a",
			},
			want: "custom:sender-a",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := interactionSessionLockKey(tt.msg); got != tt.want {
				t.Fatalf("interactionSessionLockKey() = %q, want %q", got, tt.want)
			}
		})
	}
}
