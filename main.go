package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type command struct{ path, summary, fields string }

var commands = []command{
	{"posts/update", "Show the last bookmark change", ""},
	{"posts/add", "Save a bookmark (replaces an existing URL by default)", "url! description! extended tags dt replace shared toread"},
	{"posts/delete", "Delete a bookmark", "url!"},
	{"posts/get", "Find bookmarks by URL or day", "tag dt url meta"},
	{"posts/dates", "Count bookmarks by day", "tag"},
	{"posts/recent", "List recent bookmarks", "tag count"},
	{"posts/all", "Export bookmarks", "tag start results fromdt todt meta"},
	{"posts/suggest", "Suggest tags for a URL", "url!"},
	{"tags/get", "List tags and counts", ""},
	{"tags/delete", "Remove a tag from all bookmarks", "tag!"},
	{"tags/rename", "Rename or merge a tag", "old! new!"},
	{"user/secret", "Print the private RSS key", ""},
	{"user/api_token", "Print the API token", ""},
	{"notes/list", "List notes", ""},
	{"notes/get", "Read a note by ID", "id!"},
}
var hints = map[string]string{
	"url": "Bookmark URL", "description": "Bookmark title (up to 255 characters)", "extended": "Description (up to 65536 characters)",
	"tags": "Up to 100 space-separated tags", "tag": "Up to three space-separated tags", "dt": "UTC timestamp, e.g. 2026-01-01T12:00:00Z",
	"replace": "Replace an existing bookmark (yes/no)", "shared": "Make public (yes/no)", "toread": "Mark unread (yes/no)",
	"meta": "Include change signatures (yes/no)", "count": "Result count (1 to 100)", "start": "Offset from zero", "results": "Result count",
	"fromdt": "After UTC timestamp", "todt": "Before UTC timestamp", "old": "Current tag", "new": "New tag", "id": "Note identifier",
}

func help(w io.Writer) {
	fmt.Fprintln(w, "Usage: pinboard-cli GROUP ACTION [options] [--format json|xml]\n\nSet PINBOARD_TOKEN=username:TOKEN or PINBOARD_USERNAME and PINBOARD_PASSWORD.\nUse GROUP ACTION --help for options.")
	for _, c := range commands {
		fmt.Fprintf(w, "  %-18s %s\n", strings.ReplaceAll(c.path, "/", " "), c.summary)
	}
}

var noteID = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

func validate(path, k, v string) bool {
	n := utf8.RuneCountInString(v)
	switch k {
	case "id":
		return noteID.MatchString(v)
	case "url":
		u, e := url.Parse(v)
		if e != nil {
			return false
		}
		switch u.Scheme {
		case "http", "https", "ftp", "feed":
			return u.Hostname() != ""
		case "file", "mailto", "javascript":
			return u.Path != "" || u.Opaque != ""
		}
		return false
	case "description":
		return n <= 255
	case "extended":
		return n <= 65536
	case "tag", "tags", "old", "new":
		limit := 1
		if k == "tags" {
			limit = 100
		} else if k == "tag" && path != "tags/delete" {
			limit = 3
		}
		tags := strings.Fields(v)
		for _, t := range tags {
			if strings.Contains(t, ",") || utf8.RuneCountInString(t) > 255 {
				return false
			}
		}
		return len(tags) <= limit && (len(tags) > 0 || k == "tags")
	case "dt", "fromdt", "todt":
		layout := "2006-01-02T15:04:05Z"
		if path == "posts/get" {
			layout = time.DateOnly
		}
		t, e := time.Parse(layout, v)
		return e == nil && t.Format(layout) == v && t.Year() > 0 && !t.After(time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC))
	case "meta":
		if path == "posts/all" {
			return v == "1" || v == "0"
		}
		fallthrough
	case "shared", "replace", "toread":
		return v == "yes" || v == "no"
	case "start", "count", "results":
		i, e := strconv.ParseUint(v, 10, 32)
		return e == nil && (k != "count" || (i > 0 && i <= 100))
	}
	return false
}
func parse(args []string, w io.Writer) (string, url.Values, error) {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		help(w)
		return "", nil, nil
	}
	path := args[0]
	args = args[1:]
	if !strings.Contains(path, "/") && len(args) > 0 {
		path += "/" + args[0]
		args = args[1:]
	}
	var c command
	for _, item := range commands {
		if item.path == path {
			c = item
			break
		}
	}
	if c.path == "" {
		return "", nil, errors.New("unknown command, see pinboard-cli --help")
	}
	fs := flag.NewFlagSet(path, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {
		fmt.Fprintf(w, "pinboard-cli %s [options]\n%s\n", strings.ReplaceAll(path, "/", " "), c.summary)
		fs.SetOutput(w)
		fs.PrintDefaults()
	}
	format := fs.String("format", "json", "Output format (json/xml)")
	fields := strings.Fields(c.fields)
	for _, field := range fields {
		k := strings.TrimSuffix(field, "!")
		hint := hints[k]
		switch path + " " + k {
		case "posts/get dt":
			hint = "UTC day YYYY-MM-DD"
		case "posts/all meta":
			hint = "Include change signatures (1/0)"
		case "tags/delete tag":
			hint = "Tag to delete"
		}
		if field != k {
			hint += " (required)"
		}
		fs.String(k, "", hint)
	}
	if e := fs.Parse(args); e != nil {
		if e == flag.ErrHelp {
			return "", nil, nil
		}
		return "", nil, errors.New("invalid option, see command --help")
	}
	if fs.NArg() != 0 {
		return "", nil, errors.New("unexpected argument, use named options")
	}
	if *format != "json" && *format != "xml" {
		return "", nil, errors.New("expected --format json or xml")
	}
	q := url.Values{}
	fs.Visit(func(f *flag.Flag) { q.Set(f.Name, f.Value.String()) })
	q.Set("format", *format)
	for _, field := range fields {
		k := strings.TrimSuffix(field, "!")
		v := q.Get(k)
		if k != field && strings.TrimSpace(v) == "" {
			return "", nil, fmt.Errorf("--%s is required", k)
		}
		if q.Has(k) && !validate(path, k, v) {
			return "", nil, fmt.Errorf("invalid --%s, see command --help", k)
		}
		if q.Has(k) && (k == "tags" || k == "tag" || k == "old" || k == "new") {
			q.Set(k, strings.Join(strings.Fields(v), " "))
		}
	}
	if path == "notes/get" {
		path = "notes/" + q.Get("id")
		q.Del("id")
	}
	return path, q, nil
}
func main() {
	path, q, e := parse(os.Args[1:], os.Stdout)
	if e == nil && path != "" {
		e = request(path, q, os.Stdout, client)
	}
	if e != nil {
		fmt.Fprintln(os.Stderr, "pinboard-cli:", e)
		os.Exit(1)
	}
}
