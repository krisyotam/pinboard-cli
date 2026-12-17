package main

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

type mock func(*http.Request) (*http.Response, error)

func (m mock) RoundTrip(r *http.Request) (*http.Response, error) { return m(r) }
func response(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
}
func TestEndpoints(t *testing.T) {
	const link = "https://example.org/?a=1&b=2#notes"
	cases := []struct{ path, opts, body string }{
		{"posts/update", "", "{\"update_time\":\"2025-01-01T00:00:00Z\"}"},
		{"posts/add", "url=" + link + "|description=C++ café|extended=some text|tags=a b|dt=2020-01-01T01:02:03Z|replace=no|shared=no|toread=yes", ""},
		{"posts/delete", "url=" + link, ""},
		{"posts/get", "dt=2020-01-01|tag=one two three|url=" + link + "|meta=yes", "{}"},
		{"posts/dates", "tag=one", "{}"},
		{"posts/recent", "tag=one two|count=100", "{}"},
		{"posts/all", "start=0|results=20|fromdt=2020-01-01T00:00:00Z|todt=2025-01-01T00:00:00Z|meta=1|tag=web", "[]"},
		{"posts/suggest", "url=" + link, "[]"},
		{"tags/get", "", "{\"result_code\":\"3\"}"},
		{"tags/delete", "tag=web", ""},
		{"tags/rename", "old=web|new=www", ""},
		{"user/secret", "", "{}"},
		{"user/api_token", "", "{}"},
		{"notes/list", "", "{}"},
		{"notes/get", "id=ace123", "{}"},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			t.Setenv("XDG_CACHE_HOME", t.TempDir())
			t.Setenv("PINBOARD_TOKEN", "user:fake")
			args := strings.Split(tc.path, "/")
			want := url.Values{"auth_token": {"user:fake"}, "format": {"json"}}
			path := tc.path
			if tc.opts != "" {
				for _, opt := range strings.Split(tc.opts, "|") {
					k, v, _ := strings.Cut(opt, "=")
					args = append(args, "--"+k, v)
					if k == "id" {
						path = "notes/" + v
					} else {
						want.Set(k, v)
					}
				}
			}
			body := tc.body
			if body == "" {
				body = `{"result_code":"done"}`
			}
			p, q, e := parse(args, io.Discard)
			if e != nil {
				t.Fatal(e)
			}
			h := &http.Client{Transport: mock(func(r *http.Request) (*http.Response, error) {
				if r.Method != "GET" || r.URL.String() != "https://api.pinboard.in/v1/"+path+"?"+want.Encode() {
					t.Fatal(r.URL)
				}
				return response(200, body), nil
			})}
			var out bytes.Buffer
			if e = request(p, q, &out, h); e != nil || out.String() != body+"\n" {
				t.Fatal(out.String(), e)
			}
		})
	}
}
func TestErrors(t *testing.T) {
	for _, args := range []string{"posts add --url https://example.org", "posts/delete --url nonsense", "posts/all --meta yes", "notes get --id ../secret", "posts recent --count 101", "tags rename --new z", "posts/get --dt 2025-02-30", "posts/dates --tag a,b", "posts/get --format html", "user/secret --extra"} {
		if _, _, e := parse(strings.Fields(args), io.Discard); e == nil {
			t.Error(args)
		}
	}
	for _, b := range []string{`{"result_code":"item not found"}`, "{}", "<html>"} {
		if checkResponse("posts/delete", "json", []byte(b)) == nil {
			t.Error(b)
		}
	}
	if checkResponse("tags/delete", "xml", []byte(`<result code="something went wrong"/>`)) == nil {
		t.Error("bad XML result accepted")
	}
}
func TestAuthAndLimits(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("PINBOARD_TOKEN", "")
	t.Setenv("PINBOARD_USERNAME", "test")
	t.Setenv("PINBOARD_PASSWORD", "fake")
	h := &http.Client{Transport: mock(func(r *http.Request) (*http.Response, error) {
		u, p, ok := r.BasicAuth()
		if !ok || u != "test" || p != "fake" || r.URL.Query().Has("auth_token") {
			t.Fatal("auth")
		}
		return response(200, `<result code="done"/>`), nil
	})}
	if e := request("tags/rename", url.Values{"format": {"xml"}}, io.Discard, h); e != nil {
		t.Fatal(e)
	}
	t.Setenv("PINBOARD_TOKEN", "test2:fake")
	h.Transport = mock(func(r *http.Request) (*http.Response, error) { return nil, errors.New(r.URL.String()) })
	if e := request("tags/get", url.Values{}, io.Discard, h); e == nil || strings.Contains(e.Error(), "fake") {
		t.Fatal("transport error")
	}
	t.Setenv("PINBOARD_TOKEN", "test3:fake")
	h.Transport = mock(func(r *http.Request) (*http.Response, error) {
		v := response(429, "")
		v.Header.Set("Retry-After", "45")
		return v, nil
	})
	if e := request("tags/get", url.Values{}, io.Discard, h); e == nil || !strings.Contains(e.Error(), "45s") {
		t.Fatal(e)
	}
	now := time.Now()
	for _, x := range []struct {
		seconds int
		path    string
		blocked bool
	}{{0, "posts/all", false}, {2, "posts/get", true}, {3, "posts/recent", false}, {33, "posts/recent", true}, {63, "posts/recent", false}, {299, "posts/all", true}, {300, "posts/all", false}} {
		if e := reserve("other", x.path, now.Add(time.Duration(x.seconds)*time.Second), 0); (e != nil) != x.blocked {
			t.Error(x, e)
		}
	}
}
