package httpjson

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// The secrets below are what a tracker link may carry. None may be printed, not
// even in part.
const (
	passkey  = "PASSKEYVALUE"
	pathKey  = "0a1b2c3d4e5f60718293a4b5c6d7e8f9"
	password = "hunter2"
)

// leaks reports whether s shows a recognizable part of one of the secrets.
func leaks(s string) bool {
	for _, secret := range []string{passkey, pathKey, password} {
		for i := 0; i+6 <= len(secret); i++ {
			if strings.Contains(s, secret[i:i+6]) {
				return true
			}
		}
	}
	return false
}

func TestExcerptMasksLinksAndCredentials(t *testing.T) {
	tests := []struct {
		name, in string
		want     string // "" to check only that nothing leaks
	}{
		{"query", "add https://tracker.example/dl/5?passkey=PASSKEYVALUE failed", "add https://tracker.example/dl/5?[redacted] failed"},
		{"query without a name", "https://tracker.example/dl?PASSKEYVALUE", "https://tracker.example/dl?[redacted]"},
		{"fragment", "https://tracker.example/dl#PASSKEYVALUE", "https://tracker.example/dl#[redacted]"},
		{"end of a sentence", "(see 'https://tracker.example/dl/5').", "(see 'https://tracker.example/dl/5')."},
		{"token in the path", "https://tracker.example/rss/" + pathKey + "/5", "https://tracker.example/rss/[redacted]/5"},
		{"short token in the path", "https://tracker.example/PASSKEYVALUE/announce", "https://tracker.example/[redacted]/announce"},
		{"user info", "ftp://bob:hunter2@tracker.example:21/dl", "ftp://tracker.example:21/dl"},
		{"slash in the password", "https://bob:hun/ter2hunter2@tracker.example/dl", ""},
		{"odd host", "https://bob:hunter2/dl", "https://[redacted]/dl"},
		{"port and IPv6", "http://[::1]:9696/api/v1/search?apikey=PASSKEYVALUE", "http://[::1]:9696/api/v1/search?[redacted]"},
		{"JSON", `{"downloadUrl":"https://tracker.example/dl?a=1&passkey=PASSKEYVALUE","size":5}`,
			`{"downloadUrl":"https://tracker.example/dl?[redacted]","size":5}`},
		{"escaped ampersand", `"https://tracker.example/dl?a=1\u0026passkey=PASSKEYVALUE"`, `"https://tracker.example/dl?[redacted]"`},
		{"escaped slashes", `"https:\/\/tracker.example\/` + pathKey + `\/dl?k=PASSKEYVALUE"`, `"https://tracker.example/[redacted]/dl?[redacted]"`},
		{"JSON in JSON", `{"error":"{\"url\":\"https:\\\/\\\/tracker.example\\\/dl?a=1\\u0026k=PASSKEYVALUE\"}"}`, ""},
		{"accent then parameter", `"https://tracker.example/dl?n=caf\u00e9&x=PASSKEYVALUE"`, `"https://tracker.example/dl?[redacted]"`},
		{"quote in a parameter", `"https://tracker.example/dl?n=\"a\"&x=PASSKEYVALUE"`, ""},
		{"space in a parameter", "https://tracker.example/dl?n=Salt Lanterns&x=PASSKEYVALUE", "https://tracker.example/dl?[redacted] Lanterns&[redacted]"},
		{"apostrophe in a parameter", "https://tracker.example/dl?n=a'b&x=PASSKEYVALUE", "https://tracker.example/dl?[redacted]"},
		{"HTML", `<a href="https://tracker.example/dl?a=1&amp;x=PASSKEYVALUE">`, `<a href="https://tracker.example/dl?[redacted]">`},
		{"HTML slashes", "https:&#x2F;&#x2F;tracker.example&#x2F;" + pathKey, "https://tracker.example/[redacted]"},
		{"line break", "https://tracker.example/dl?a=1\n&x=PASSKEYVALUE", ""},
		{"unprintable character", "pass\x00key=PASSKEYVALUE", "passkey=[redacted]"},
		{"relative link", "GET /1/download?apikey=PASSKEYVALUE&link=abc: 404", "GET /1/download?[redacted] 404"},
		{"link in a link", "/1/download?link=https%3A%2F%2Ftracker.example%2F" + pathKey, "/1/download?[redacted]"},
		{"encoded link", "bad https%3A%2F%2Ftracker.example%2Fdl%3Fx%3DPASSKEYVALUE link", "bad [redacted] link"},
		{"twice encoded link", "bad https%253A%252F%252Ftracker.example%252FPASSKEYVALUE", "bad [redacted]"},
		{"magnet", "magnet:?xt=urn:btih:" + pathKey + "&tr=https%3A%2F%2Ftracker.example%2FPASSKEYVALUE x", "magnet:[redacted] x"},
		{"magnet with a space", "magnet:?dn=Salt Lanterns&tr=udp://tracker.example/PASSKEYVALUE/announce", ""},
		{"cut link", `{"guid":"https://tracker.example/dl/5?passkey=PASSKEYVA`, `{"guid":"https://tracker.example/dl/5?[redacted]`},
		{"cut before the value", "https://tracker.example/dl/5?pass", "https://tracker.example/dl/5?[redacted]"},
		{"cut in the path", "https://tracker.example/rss/" + pathKey[:18], "https://tracker.example/rss/[redacted]"},

		{"field", `{"apikey":"PASSKEYVALUE","title":"x"}`, `{"apikey":[redacted],"title":"x"}`},
		{"field with a space in it", `{"Pass_Key": "PASS PASSKEYVALUE", "a":1}`, `{"Pass_Key": [redacted], "a":1}`},
		{"field with a quote in it", `{"password":"a\"PASSKEYVALUE"}`, `{"password":[redacted]}`},
		{"field in JSON in JSON", `{"error":"{\"accessToken\":\"PASSKEYVALUE\"}"}`, ""},
		{"cut field", `{"refreshToken":"PASSKEYV`, `{"refreshToken":[redacted]`},
		{"setting", "invalid api_key = PASSKEYVALUE, sorry", "invalid api_key = [redacted], sorry"},
		{"encoded setting", "passkey%3DPASSKEYVALUE", "passkey%3D[redacted]"},
		{"header", "X-Api-Key: PASSKEYVALUE", "X-Api-Key: [redacted]"},
		{"authorization", "Authorization: Bearer PASSKEYVALUE", "Authorization: [redacted]"},
		{"bearer", "refused Bearer PASSKEYVALUE", "refused Bearer [redacted]"},
		{"token alone", "unknown user " + pathKey, "unknown user [redacted]"},

		{"nothing to hide", `{"error":"DuplicateRequest","message":"You have already requested this audiobook","author":"Ada Moreau"}`,
			`{"error":"DuplicateRequest","message":"You have already requested this audiobook","author":"Ada Moreau"}`},
		{"identifiers", "PrismaClientKnownRequestError in v1.4.0: request 42, token expired", "PrismaClientKnownRequestError in v1.4.0: request 42, token expired"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := excerpt(tt.in, nil)
			if leaks(got) || tt.want != "" && got != tt.want {
				t.Errorf("excerpt(%s)\n got %s\nwant %s", tt.in, got, tt.want)
			}
			if again := excerpt(got, nil); leaks(again) {
				t.Errorf("a second pass leaks: %s", again)
			}
		})
	}
}

// The cut of the excerpt must never uncover what a mask would have hidden,
// wherever it falls.
func TestExcerptCutNeverLeaks(t *testing.T) {
	const link = `https:\/\/bob:hunter2@tracker.example\/` + pathKey + `\/dl?a=1\u0026passkey=PASSKEYVALUE`
	for n := range 260 {
		text := strings.Repeat("a ", n/2) + strings.Repeat("b", n%2) + `"` + link + `"`
		if got := excerpt(text, nil); leaks(got) {
			t.Fatalf("after %d characters: %s", n, got)
		}
	}
	for n := range len(link) {
		if got := excerpt(link[:n], nil); leaks(got) {
			t.Fatalf("link cut after %d characters: %s", n, got)
		}
	}
}

func TestExcerptKnownSecretInAnotherEscape(t *testing.T) {
	const secret = `ab/cd&ef`
	for _, echo := range []string{`ab\/cd&ef`, `ab\/cd\u0026ef`, `ab&#x2F;cd&amp;ef`, `ab%2Fcd%26ef`} {
		if got := excerpt("wrong "+echo, []string{secret}); got != "wrong [redacted]" {
			t.Errorf("excerpt(%s) = %s", echo, got)
		}
	}
}

func TestErrorsNeverShowALink(t *testing.T) {
	const link = "https://bob:hunter2@tracker.example/" + pathKey + "/dl?passkey=PASSKEYVALUE"
	get := Request{Method: http.MethodGet, Path: "/api/x"}

	for name, h := range map[string]http.HandlerFunc{
		"error status": reply(500, `{"error":"cannot add `+link+`"}`),
		"unexpected":   reply(200, `{"other":[{"guid":"`+link+`"}]}`),
		"cut":          reply(200, `{"items":["`+link),
		"web page":     reply(200, `<a href="`+link+`">`),
		"redirect":     func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, link, http.StatusFound) },
		"broken redirect": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", link+"%zz\x7f")
			w.WriteHeader(http.StatusFound)
		},
	} {
		for _, dst := range []any{&listAnswer{}, nil} {
			c, _ := serve(t, h)
			err := c.Do(t.Context(), get, dst)
			if err == nil {
				if dst != nil || name == "error status" {
					t.Errorf("%s: no error", name)
				}
				continue
			}
			checkChain(t, name, err)
		}
	}
}

// checkChain looks at every error a caller could reach and print.
func checkChain(t *testing.T, name string, err error) {
	t.Helper()
	for ; err != nil; err = errors.Unwrap(err) {
		if s := fmt.Sprintf("%v %+v %#v", err, err, err); leaks(s) {
			t.Errorf("%s: %s", name, s)
		}
	}
}

type failingTransport struct{ err error }

func (f failingTransport) RoundTrip(*http.Request) (*http.Response, error) { return nil, f.err }

type failingBody struct{ err error }

func (f failingBody) Read([]byte) (int, error) { return 0, f.err }
func (f failingBody) Close() error             { return nil }

type bodyTransport struct{ err error }

func (f bodyTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: failingBody(f), Request: r}, nil
}

func TestTransportErrorsNeverShowALink(t *testing.T) {
	const link = "https://bob:hunter2@tracker.example/" + pathKey + "/dl?passkey=PASSKEYVALUE"
	nested := &url.Error{Op: "Get", URL: link, Err: fmt.Errorf("proxy: %w", &url.Error{Op: "Get", URL: link, Err: io.ErrUnexpectedEOF})}
	quoted := errors.New("malformed answer to " + link)
	for name, transport := range map[string]http.RoundTripper{
		"nested":      failingTransport{nested},
		"quoted":      failingTransport{quoted},
		"nested body": bodyTransport{nested},
		"quoted body": bodyTransport{quoted},
	} {
		c, err := New("demo", "http://example.org", &http.Client{Transport: transport})
		if err != nil {
			t.Fatal(err)
		}
		err = c.Do(t.Context(), Request{Method: http.MethodGet, Path: "/api/x"}, &listAnswer{})
		if err == nil {
			t.Fatalf("%s: no error", name)
		}
		checkChain(t, name, err)
	}

	c, err := New("demo", "http://example.org", &http.Client{Transport: failingTransport{fmt.Errorf("%s: %w", link, context.DeadlineExceeded)}})
	if err != nil {
		t.Fatal(err)
	}
	err = c.Do(t.Context(), Request{Method: http.MethodGet, Path: "/api/x"}, &listAnswer{})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("the timeout is lost: %v", err)
	}
	checkChain(t, "timeout", err)
}
