//go:build !windows

package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hbinhng/claude-credentials-manager/internal/share"
)

// TestRunLaunchRemote_BaseURLKeepsPath verifies the ticket's base path
// survives into ANTHROPIC_BASE_URL handed to claude.
func TestRunLaunchRemote_BaseURLKeepsPath(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "env.txt")
	script := "#!/bin/sh\nprintf '%s' \"$ANTHROPIC_BASE_URL\" > " + out + "\n"
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	for _, c := range []struct {
		ticket share.Ticket
		want   string
	}{
		{share.Ticket{Scheme: "https", Host: "gw.example.com", Path: "/ccm", Token: "tok"}, "https://gw.example.com/ccm"},
		{share.Ticket{Scheme: "http", Host: "h:8080", Token: "tok"}, "http://h:8080"},
	} {
		if err := runLaunchRemote(c.ticket.Encode(), nil); err != nil {
			t.Fatalf("runLaunchRemote: %v", err)
		}
		got, _ := os.ReadFile(out)
		if strings.TrimSpace(string(got)) != c.want {
			t.Errorf("ANTHROPIC_BASE_URL = %q, want %q", got, c.want)
		}
	}
}
