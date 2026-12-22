// Package readmeabook is a client for the ReadMeABook API: the Audible catalogue,
// the tracker searches and the download requests.
package readmeabook

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"audiosort/internal/acquire"
	"audiosort/internal/httpjson"
)

// Client implements acquire.Catalog and acquire.Downloader. It logs in on first
// use and is safe for concurrent use.
type Client struct {
	api      *httpjson.Client
	user     string
	password string

	// pagePause spaces out the pages of a series, which the server fetches from
	// Audible one by one.
	pagePause time.Duration

	mu    sync.Mutex
	token string
}

var (
	_ acquire.Catalog    = (*Client)(nil)
	_ acquire.Downloader = (*Client)(nil)
)

// New returns a client for the ReadMeABook server at baseURL, with a local
// account. It does not contact the server. A nil hc gives a default client.
func New(baseURL, user, password string, hc *http.Client) (*Client, error) {
	api, err := httpjson.New("readmeabook", baseURL, hc)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(user) == "" || password == "" {
		return nil, errors.New("readmeabook: missing user name or password")
	}
	return &Client{api: api, user: user, password: password, pagePause: 300 * time.Millisecond}, nil
}

func (c *Client) get(ctx context.Context, path string, query url.Values, dst any) error {
	return c.do(ctx, httpjson.Request{Method: http.MethodGet, Path: path, Query: query}, dst)
}

// post is for the calls about releases: their answers hold download links, which
// may carry the passkey of a tracker.
func (c *Client) post(ctx context.Context, path string, body, dst any) error {
	return c.do(ctx, httpjson.Request{Method: http.MethodPost, Path: path, Body: body, PrivateAnswer: true}, dst)
}

// do sends r with the session token. When the server refuses the token (401) it
// logs in again and sends r a second time, once. That is safe for a POST too: a
// request refused with a 401 did nothing. Nothing else is ever sent twice.
func (c *Client) do(ctx context.Context, r httpjson.Request, dst any) error {
	token, err := c.session(ctx, "")
	if err != nil {
		return err
	}
	err = c.send(ctx, r, token, dst)
	if e, ok := errors.AsType[*httpjson.Error](err); !ok || e.Status != http.StatusUnauthorized {
		return err
	}
	if token, err = c.session(ctx, token); err != nil {
		return err
	}
	return c.send(ctx, r, token, dst)
}

func (c *Client) send(ctx context.Context, r httpjson.Request, token string, dst any) error {
	r.Header = map[string]string{"Authorization": "Bearer " + token}
	r.Secrets = []string{token, c.password}
	return c.api.Do(ctx, r, dst)
}

// session returns the current token, logging in when there is none or when it is
// still the refused one (another call may have renewed it already).
func (c *Client) session(ctx context.Context, refused string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token != "" && c.token != refused {
		return c.token, nil
	}
	c.token = ""
	var answer loginAnswer
	err := c.api.Do(ctx, httpjson.Request{
		Method:        http.MethodPost,
		Path:          "/api/auth/local/login",
		Body:          map[string]string{"username": c.user, "password": c.password},
		Secrets:       []string{c.password, c.user},
		PrivateAnswer: true,
	}, &answer)
	if err != nil {
		return "", err
	}
	c.token = answer.AccessToken
	return c.token, nil
}

type loginAnswer struct {
	AccessToken string `json:"accessToken"`
}

func (a *loginAnswer) Check() error {
	if a.AccessToken == "" {
		return errors.New("no access token")
	}
	return nil
}

// outcome is embedded in the answers that may carry a failure with a 2xx status.
type outcome struct {
	Success *bool         `json:"success"`
	Message httpjson.Text `json:"message"`
}

func (o *outcome) Check() error {
	if o.Success != nil && !*o.Success {
		return fmt.Errorf("the server reports a failure: %s", cmp.Or(o.Message, "no reason given"))
	}
	return nil
}
