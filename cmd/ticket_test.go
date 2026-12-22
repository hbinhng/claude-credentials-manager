package cmd

import (
	"bytes"
	"strings"
	"testing"

	"github.com/hbinhng/claude-credentials-manager/internal/share"
	"github.com/spf13/pflag"
)

func TestBuildTicket_HappyPath(t *testing.T) {
	got, err := buildTicket("https://abc.trycloudflare.com", "tok")
	if err != nil {
		t.Fatalf("buildTicket: %v", err)
	}
	dec, err := share.DecodeTicket(got)
	if err != nil {
		t.Fatalf("DecodeTicket(%q): %v", got, err)
	}
	want := share.Ticket{
		Scheme: "https",
		Host:   "abc.trycloudflare.com",
		Token:  "tok",
	}
	if dec != want {
		t.Errorf("decoded = %+v, want %+v", dec, want)
	}
}

func TestBuildTicket_HappyPathVariants(t *testing.T) {
	cases := []struct {
		name     string
		endpoint string
		token    string
		want     share.Ticket
	}{
		{
			name:     "http with port",
			endpoint: "http://abc.com:8080",
			token:    "tok",
			want:     share.Ticket{Scheme: "http", Host: "abc.com:8080", Token: "tok"},
		},
		{
			name:     "ipv6 literal",
			endpoint: "https://[::1]:8080",
			token:    "tok",
			want:     share.Ticket{Scheme: "https", Host: "[::1]:8080", Token: "tok"},
		},
		{
			name:     "redundant default port preserved verbatim",
			endpoint: "https://abc.com:443",
			token:    "tok",
			want:     share.Ticket{Scheme: "https", Host: "abc.com:443", Token: "tok"},
		},
		{
			name:     "base path",
			endpoint: "https://abc.com/ccm",
			token:    "tok",
			want:     share.Ticket{Scheme: "https", Host: "abc.com", Path: "/ccm", Token: "tok"},
		},
		{
			name:     "nested base path with trailing slash and port",
			endpoint: "http://abc.com:8080/a/b/",
			token:    "tok",
			want:     share.Ticket{Scheme: "http", Host: "abc.com:8080", Path: "/a/b", Token: "tok"},
		},
		{
			name:     "bare trailing slash is no path",
			endpoint: "https://abc.com/",
			token:    "tok",
			want:     share.Ticket{Scheme: "https", Host: "abc.com", Token: "tok"},
		},
		{
			name:     "token with full unreserved alphabet",
			endpoint: "https://abc.com",
			token:    "AZaz09-._~",
			want:     share.Ticket{Scheme: "https", Host: "abc.com", Token: "AZaz09-._~"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := buildTicket(c.endpoint, c.token)
			if err != nil {
				t.Fatalf("buildTicket: %v", err)
			}
			dec, err := share.DecodeTicket(got)
			if err != nil {
				t.Fatalf("DecodeTicket: %v", err)
			}
			if dec != c.want {
				t.Errorf("decoded = %+v, want %+v", dec, c.want)
			}
		})
	}
}

func TestBuildTicket_Validation(t *testing.T) {
	cases := []struct {
		name      string
		endpoint  string
		token     string
		errSubstr string
	}{
		{"empty endpoint", "", "tok", "--from-endpoint is required"},
		{"unparseable url", "https://%zz.com", "tok", "invalid URL escape"},
		{"non-http scheme", "ftp://abc.com", "tok", "scheme must be http or https"},
		{"missing host", "https://", "tok", "missing host"},
		{"query with path", "https://abc.com/ccm?q=1", "tok", "query not allowed"},
		{"fragment with path", "https://abc.com/ccm#f", "tok", "fragment not allowed"},
		{"query string", "https://abc.com?q=1", "tok", "query not allowed"},
		{"fragment", "https://abc.com#frag", "tok", "fragment not allowed"},
		{"userinfo", "https://user@abc.com", "tok", "userinfo not allowed"},
		{"empty token", "https://abc.com", "", "--from-access-token is required"},
		{"whitespace token", "https://abc.com", "  ", `byte 0 is " "`},
		{"token with @", "https://abc.com", "bad@token", `byte 3 is "@"`},
		{"token with :", "https://abc.com", "bad:token", `byte 3 is ":"`},
		{"token with /", "https://abc.com", "bad/token", `byte 3 is "/"`},
		{"token with +", "https://abc.com", "bad+token", `byte 3 is "+"`},
		{"token with =", "https://abc.com", "bad=token", `byte 3 is "="`},
		{"token with %", "https://abc.com", "ab%41", `byte 2 is "%"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := buildTicket(c.endpoint, c.token)
			if err == nil {
				t.Fatalf("buildTicket returned %q, want error containing %q", got, c.errSubstr)
			}
			if !strings.Contains(err.Error(), c.errSubstr) {
				t.Errorf("err = %v, want substring %q", err, c.errSubstr)
			}
		})
	}
}

// resetTicketFlags clears the .Changed and stored value on every flag of
// ticketCmd. Cobra's MarkFlagRequired checks flag.Changed, which sticks
// across Execute() calls within the same process — without this reset,
// a second invocation that omits a required flag would still satisfy
// the requirement because the previous test set it.
func resetTicketFlags(t *testing.T) {
	t.Helper()
	ticketCmd.Flags().VisitAll(func(f *pflag.Flag) {
		_ = f.Value.Set(f.DefValue)
		f.Changed = false
	})
}

// TestTicketCmd_HappyPath runs the full Cobra plumbing and confirms a
// single base64 line on stdout that decodes to the expected ticket.
func TestTicketCmd_HappyPath(t *testing.T) {
	resetTicketFlags(t)
	var stdout, stderr bytes.Buffer
	rootCmd.SetOut(&stdout)
	rootCmd.SetErr(&stderr)
	rootCmd.SetArgs([]string{"ticket", "--from-endpoint", "https://abc.com", "--from-access-token", "tok"})
	t.Cleanup(func() {
		rootCmd.SetOut(nil)
		rootCmd.SetErr(nil)
		rootCmd.SetArgs(nil)
		resetTicketFlags(t)
	})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Execute: %v (stderr=%s)", err, stderr.String())
	}
	out := strings.TrimRight(stdout.String(), "\n")
	if strings.Contains(out, "\n") {
		t.Errorf("stdout has multiple lines: %q", stdout.String())
	}
	dec, err := share.DecodeTicket(out)
	if err != nil {
		t.Fatalf("DecodeTicket(%q): %v", out, err)
	}
	want := share.Ticket{Scheme: "https", Host: "abc.com", Token: "tok"}
	if dec != want {
		t.Errorf("decoded = %+v, want %+v", dec, want)
	}
}

// TestTicketCmd_RunEErrorPropagates confirms that a validation error
// from buildTicket is surfaced through the Cobra RunE return.
func TestTicketCmd_RunEErrorPropagates(t *testing.T) {
	resetTicketFlags(t)
	var stdout, stderr bytes.Buffer
	rootCmd.SetOut(&stdout)
	rootCmd.SetErr(&stderr)
	rootCmd.SetArgs([]string{"ticket", "--from-endpoint", "ftp://abc.com", "--from-access-token", "tok"})
	t.Cleanup(func() {
		rootCmd.SetOut(nil)
		rootCmd.SetErr(nil)
		rootCmd.SetArgs(nil)
		resetTicketFlags(t)
	})

	err := rootCmd.Execute()
	if err == nil {
		t.Fatalf("Execute returned nil, want validation error")
	}
	if !strings.Contains(err.Error(), "scheme must be http or https") {
		t.Errorf("err = %v, want scheme validation message", err)
	}
}

// TestTicketCmd_MissingFlag confirms MarkFlagRequired is wired up.
func TestTicketCmd_MissingFlag(t *testing.T) {
	resetTicketFlags(t)
	var stdout, stderr bytes.Buffer
	rootCmd.SetOut(&stdout)
	rootCmd.SetErr(&stderr)
	rootCmd.SetArgs([]string{"ticket", "--from-endpoint", "https://abc.com"})
	t.Cleanup(func() {
		rootCmd.SetOut(nil)
		rootCmd.SetErr(nil)
		rootCmd.SetArgs(nil)
		resetTicketFlags(t)
	})

	err := rootCmd.Execute()
	if err == nil {
		t.Fatalf("Execute returned nil, want error for missing required flag")
	}
	if !strings.Contains(err.Error(), "from-access-token") {
		t.Errorf("err = %v, want mention of from-access-token", err)
	}
}
