package share

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestTicketPathRoundTrip(t *testing.T) {
	cases := []struct {
		name     string
		in       Ticket
		wantPath string
		wantBase string
	}{
		{"none", Ticket{Scheme: "https", Token: "tk", Host: "h.example"}, "", "https://h.example"},
		{"one segment", Ticket{Scheme: "https", Token: "tk", Host: "h.example", Path: "/ccm"}, "/ccm", "https://h.example/ccm"},
		{"nested + port", Ticket{Scheme: "http", Token: "tk", Host: "h:8080", Path: "/a/b"}, "/a/b", "http://h:8080/a/b"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := DecodeTicket(c.in.Encode())
			if err != nil {
				t.Fatalf("DecodeTicket: %v", err)
			}
			if got != c.in || got.Path != c.wantPath {
				t.Errorf("round trip: got %+v, want %+v", got, c.in)
			}
			if b := got.BaseURL(); b != c.wantBase {
				t.Errorf("BaseURL() = %q, want %q", b, c.wantBase)
			}
		})
	}
}

func TestDecodeTicketNormalizesPath(t *testing.T) {
	for in, want := range map[string]string{
		"https://tk@h.example/":      "",
		"https://tk@h.example/ccm/":  "/ccm",
		"https://tk@h.example/a//b/": "/a//b",
	} {
		got, err := DecodeTicket(encodeRaw(in))
		if err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		if got.Path != want {
			t.Errorf("%s: Path = %q, want %q", in, got.Path, want)
		}
	}
}

func TestDecodeTicketRejectsQueryAndFragment(t *testing.T) {
	for _, in := range []string{"https://tk@h.example/p?x=1", "https://tk@h.example/p#f"} {
		if _, err := DecodeTicket(encodeRaw(in)); err == nil {
			t.Errorf("DecodeTicket(%q) succeeded, want error", in)
		}
	}
}

func TestPassthroughStateHonoursPath(t *testing.T) {
	a := newPassthroughEntryState(Ticket{Scheme: "https", Host: "h.example", Token: "t", Path: "/one"})
	b := newPassthroughEntryState(Ticket{Scheme: "https", Host: "h.example", Token: "t", Path: "/two"})
	c := newPassthroughEntryState(Ticket{Scheme: "https", Host: "h.example", Token: "t"})
	if a.upstreamURL() != "https://h.example/one" {
		t.Errorf("upstreamURL = %q", a.upstreamURL())
	}
	if a.credName() != "pt:h.example/one" {
		t.Errorf("credName = %q", a.credName())
	}
	if a.credID() == b.credID() || a.credID() == c.credID() {
		t.Errorf("pool ids must differ per path: %s %s %s", a.credID(), b.credID(), c.credID())
	}
}

func TestFetchPassthroughUsageUsesPath(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Write([]byte(`{"v":1}`))
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	_, _ = fetchPassthroughUsage(Ticket{Scheme: "http", Host: host, Token: "t", Path: "/pre/fix"})
	if gotPath != "/pre/fix/ccm-share/usage" {
		t.Errorf("probe path = %q, want /pre/fix/ccm-share/usage", gotPath)
	}
}

func TestDirectorPassthroughPrependsTicketPath(t *testing.T) {
	p, _ := NewProxy("127.0.0.1:0")
	defer p.Close()
	p.accessToken = "secret"
	p.viaID = "me"
	p.captured = http.Header{}
	p.mode = modeServing

	pt := newPassthroughEntryState(Ticket{Scheme: "https", Host: "u.example", Token: "tk", Path: "/ccm"})
	e := &poolEntry{state: pt, status: statusActivated}
	pool := makePool(pt.credID(), false, map[string]*poolEntry{pt.credID(): e})
	p.pool = pool

	req, _ := http.NewRequest("POST", "/v1/messages?beta=true", nil)
	ctx := context.WithValue(req.Context(), ctxKeyRealToken, "tk")
	ctx = context.WithValue(ctx, ctxKeyView, pool.activatedView())
	req = req.WithContext(ctx)
	p.director(req)

	if req.URL.Path != "/ccm/v1/messages" {
		t.Errorf("Path = %q, want /ccm/v1/messages", req.URL.Path)
	}
	if req.URL.RawQuery != "beta=true" {
		t.Errorf("RawQuery = %q", req.URL.RawQuery)
	}
}

func TestDirectorLocalProxyPrependsUpstreamPath(t *testing.T) {
	var gotPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		io.WriteString(w, "ok")
	}))
	defer upstream.Close()
	prev := SetUpstreamBaseForTest(upstream.URL + "/gw")
	defer SetUpstreamBaseForTest(prev)

	lp, err := newLocalProxyInternal(&fakeTokenSource{token: "x"}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer lp.Close()
	go func() { _ = lp.Start() }()
	waitForListener(t, lp.Addr())
	resp, err := http.Post(lp.Addr()+"/v1/messages", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if gotPath != "/gw/v1/messages" {
		t.Errorf("upstream saw %q, want /gw/v1/messages", gotPath)
	}
}

func TestJoinURLPath(t *testing.T) {
	for _, c := range []struct{ a, b, want string }{
		{"", "/v1/messages", "/v1/messages"},
		{"/ccm", "/v1/messages", "/ccm/v1/messages"},
		{"/ccm/", "/v1/messages", "/ccm/v1/messages"},
		{"/ccm", "v1", "/ccm/v1"},
		{"/ccm", "", "/ccm"},
	} {
		if got := joinURLPath(c.a, c.b); got != c.want {
			t.Errorf("joinURLPath(%q,%q) = %q, want %q", c.a, c.b, got, c.want)
		}
	}
}

func TestIsMessagesPath(t *testing.T) {
	for p, want := range map[string]bool{
		"/v1/messages":                  true,
		"/ccm/v1/messages":              true,
		"/v1/messages/count_tokens":     false,
		"/ccm/v1/messages/count_tokens": false,
		"/v1/models":                    false,
	} {
		if got := isMessagesPath(p); got != want {
			t.Errorf("isMessagesPath(%q) = %v, want %v", p, got, want)
		}
	}
}

func encodeRaw(raw string) string { return base64.StdEncoding.EncodeToString([]byte(raw)) }

func TestRewriteToUpstreamPreservesEncoding(t *testing.T) {
	up, _ := url.Parse("https://gw.example/a%2Fb")
	req, _ := http.NewRequest("POST", "http://local/v1/x%2Fy", nil)
	rewriteToUpstream(req, up)
	if got := req.URL.EscapedPath(); got != "/a%2Fb/v1/x%2Fy" {
		t.Errorf("EscapedPath = %q, want /a%%2Fb/v1/x%%2Fy", got)
	}
	if req.Host != "gw.example" || req.URL.Host != "gw.example" {
		t.Errorf("host not rewritten: %q / %q", req.Host, req.URL.Host)
	}
}
