//go:build darwin

package settings

import (
	"strings"
	"testing"
)

// TestLoginItemAnswers covers what the settings count on: the login item of
// the app says whether it is on, and takes an order, or says why it cannot,
// where a test binary, which no bundle holds, is refused.
func TestLoginItemAnswers(t *testing.T) {
	noBundle(t)

	if LaunchAtLogin() {
		t.Error("a binary that no bundle holds has a login item")
	}
	err := SetLaunchAtLogin(false)
	if err == nil {
		t.Fatal("a binary that no bundle holds took a login item")
	}
	if !strings.Contains(err.Error(), "not a bundle") {
		t.Errorf("err = %q, want the login item refused: no bundle holds the test binary", err)
	}
}
