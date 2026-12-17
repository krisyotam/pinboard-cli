package main

import (
	"crypto/sha256"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var client = &http.Client{Timeout: 90 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func interval(path string) time.Duration {
	switch path {
	case "posts/all":
		return 5 * time.Minute
	case "posts/recent":
		return time.Minute
	}
	return 3 * time.Second
}

// Serialize reservations across processes. Only deadlines and a backoff counter
// are stored. Reject early calls instead of silently queuing a write.
func reserve(user, path string, now time.Time, retry time.Duration) error {
	root, e := os.UserCacheDir()
	if e != nil {
		return e
	}
	dir := filepath.Join(root, "pinboard-cli")
	if e = os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	name := filepath.Join(dir, fmt.Sprintf("%x", sha256.Sum256([]byte(strings.ToLower(user)))))
	f, e := os.OpenFile(name+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return e
	}
	defer f.Close()
	if e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX); e != nil {
		return e
	}
	state := map[string]int64{}
	b, e := os.ReadFile(name)
	if e == nil {
		if json.Unmarshal(b, &state) != nil || state == nil {
			return errors.New("invalid rate limit cache")
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	wait := time.Unix(0, max(state["global"], state[path])).Sub(now)
	if retry == 0 && wait > 0 {
		return fmt.Errorf("rate limit, retry in %s", wait.Truncate(time.Second)+time.Second)
	}
	if retry > 0 {
		if now.UnixNano()-state["last429"] > int64(time.Hour) {
			state["delay"] = 0
		}
		delay := max(interval(path), min(2*time.Duration(state["delay"]), time.Hour))
		state["last429"] = now.UnixNano()
		state["delay"] = int64(delay)
		retry = max(retry, delay)
	}
	state["global"] = now.Add(max(3*time.Second, retry)).UnixNano()
	if interval(path) > 3*time.Second {
		state[path] = now.Add(max(interval(path), retry)).UnixNano()
	}
	b, e = json.Marshal(state)
	if e != nil {
		return e
	}
	if e = os.WriteFile(name+".new", b, 0600); e != nil {
		return e
	}
	if e = os.Rename(name+".new", name); e != nil {
		return e
	}
	if retry > 0 {
		return fmt.Errorf("HTTP 429, retry in %s", retry)
	}
	return nil
}

func request(path string, q url.Values, w io.Writer, h *http.Client) error {
	token := os.Getenv("PINBOARD_TOKEN")
	user, pass := os.Getenv("PINBOARD_USERNAME"), os.Getenv("PINBOARD_PASSWORD")
	if token != "" {
		var key string
		user, key, _ = strings.Cut(token, ":")
		if user == "" || key == "" || strings.ContainsAny(token, " \r\n\t") {
			return errors.New("expected PINBOARD_TOKEN in username:TOKEN format")
		}
		q.Set("auth_token", token)
	} else if user == "" || pass == "" {
		return errors.New("set PINBOARD_TOKEN or PINBOARD_USERNAME and PINBOARD_PASSWORD")
	}
	req, e := http.NewRequest(http.MethodGet, "https://api.pinboard.in/v1/"+path+"?"+q.Encode(), nil)
	if e != nil {
		return errors.New("cannot construct request")
	}
	if token == "" {
		req.SetBasicAuth(user, pass)
	}
	req.Header.Set("User-Agent", "pinboard-cli/1.0")
	if e = reserve(user, path, time.Now(), 0); e != nil {
		return e
	}
	resp, e := h.Do(req)
	// net/http errors can include the full URL, including auth_token.
	if e != nil {
		return errors.New("request failed, check connectivity and verify any write before retrying")
	}
	defer resp.Body.Close()
	if resp.StatusCode == 429 {
		now := time.Now()
		value := resp.Header.Get("Retry-After")
		delay := time.Second
		if n, err := strconv.ParseUint(value, 10, 32); err == nil {
			delay = max(delay, time.Duration(n)*time.Second)
		} else if t, err := http.ParseTime(value); err == nil {
			delay = max(delay, t.Sub(now))
		}
		return reserve(user, path, now, delay)
	}
	if resp.StatusCode != 200 {
		return fmt.Errorf("Pinboard returned HTTP %d", resp.StatusCode)
	}
	data, e := io.ReadAll(resp.Body)
	if e != nil {
		return errors.New("incomplete response")
	}
	if e = checkResponse(path, q.Get("format"), data); e != nil {
		return e
	}
	if len(data) > 0 && data[len(data)-1] != '\n' {
		data = append(data, '\n')
	}
	_, e = w.Write(data)
	return e
}

func checkResponse(path, format string, data []byte) error {
	write := path == "posts/add" || path == "posts/delete" || path == "tags/delete" || path == "tags/rename"
	var code string
	if format == "json" {
		if !json.Valid(data) {
			return errors.New("invalid JSON response")
		}
		var fields map[string]json.RawMessage
		if json.Unmarshal(data, &fields) == nil {
			if raw := fields["result_code"]; raw != nil {
				// Tag names can themselves be "result_code".
				if path != "tags/get" || len(fields) == 1 {
					if json.Unmarshal(raw, &code) != nil && write {
						return errors.New("invalid result code")
					}
					if path == "tags/get" {
						if _, err := strconv.Atoi(code); err == nil {
							code = ""
						}
					}
				}
			}
		}
	} else {
		var result struct {
			XMLName xml.Name
			Code    string `xml:"code,attr"`
		}
		if xml.Unmarshal(data, &result) != nil {
			return errors.New("invalid XML response")
		}
		if result.XMLName.Local == "result" {
			code = result.Code
		}
	}
	if (write || code != "") && code != "done" {
		switch code {
		case "item not found", "something went wrong", "invalid url", "bookmark already exists":
			return errors.New(code)
		}
		return errors.New("Pinboard did not confirm success")
	}
	return nil
}
