//go:build e2e

package e2e

import (
	"strings"
	"testing"

	"github.com/codigos-cruzados/chatisimo/internal/fakediscord"
)

// TestCopuchaConfigE2E stays away from a subscription and from /copucha, because the binary would
// then request the real sources.
func TestCopuchaConfigE2E(t *testing.T) {
	t.Parallel()

	s := newGuild(t, 2)
	manager := s.fake.AddUser(fakediscord.User{Name: "Manager", Locale: "es-419"})
	created.add("user snowflake", manager.ID)
	s.fake.AddMember(s.guild, manager)
	member := s.fake.AddUser(fakediscord.User{Name: "Member", Locale: "en-US"})
	created.add("user snowflake", member.ID)
	s.fake.AddMember(s.guild, member)
	err := s.fake.SetMemberPermissions(s.guild, manager, "32")
	if err != nil {
		t.Fatalf("SetMemberPermissions: %v", err)
	}

	denied := s.slash(t, member, "/copucha-config/list", nil)
	if denied.message.EphemeralFor != member.ID || !strings.Contains(denied.text, "Manage Server") {
		t.Errorf("member /copucha-config/list = %q, want an ephemeral refusal", denied.text)
	}
	empty := s.slash(t, manager, "/copucha-config/list", nil)
	if empty.message.EphemeralFor != manager.ID || !strings.Contains(empty.text, "Ningún canal") {
		t.Errorf("manager /copucha-config/list = %q, want no subscriptions", empty.text)
	}
	unavailable := s.slash(t, manager, "/copucha-config/subscribe", map[string]any{
		"channel": s.guild.ChannelID, "topic": "videos-virales",
	})
	if !strings.Contains(unavailable.text, "no está disponible") {
		t.Errorf("subscribe without the YouTube key = %q, want it unavailable", unavailable.text)
	}
	nothing := s.slash(t, manager, "/copucha-config/unsubscribe", map[string]any{"channel": s.guild.ChannelID})
	if !strings.Contains(nothing.text, "no tiene esa suscripción") {
		t.Errorf("unsubscribe = %q, want nothing to remove", nothing.text)
	}
}
