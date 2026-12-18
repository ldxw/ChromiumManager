package main

import "testing"

func TestShimTicketForNoRenewal(t *testing.T) {
	// 票据入站必须原样透传，不能签新票续命（这是本次修复的核心，且不依赖 DB）。
	const inbound = "a1b2c3d4-inbound-ticket"
	got := shimTicketFor("long-key", "profile", inbound, true)
	if got != inbound {
		t.Errorf("票据入站应透传原票 %q，实际 %q", inbound, got)
	}
}
