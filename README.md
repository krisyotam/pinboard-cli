# pinboard-cli

A command-line client for [Pinboard](https://pinboard.in/) written in Go. Manage bookmarks and tags, read notes, and export your bookmarks as JSON or XML.

## Install

Download the [Linux x86-64 binary and checksum](https://github.com/krisyotam/pinboard-cli/releases/latest) or install from source with Go 1.22 or later on Linux.

```sh
go install github.com/krisyotam/pinboard-cli@latest
```

If you downloaded the binary, run these commands in the download directory. Make sure `~/.local/bin` is on your PATH.

```sh
sha256sum -c SHA256SUMS
install -Dm755 pinboard-cli-linux-amd64 "$HOME/.local/bin/pinboard-cli"
```

## Connect to Pinboard

Get your token from [Pinboard settings](https://pinboard.in/settings/password). In Bash, paste the complete `username:TOKEN` value at the prompt. The prompt hides your input and keeps the token out of shell history.

```bash
read -rs -p 'Pinboard token: ' PINBOARD_TOKEN
echo
export PINBOARD_TOKEN
pinboard-cli posts recent --count 5
```

For HTTP Basic authentication, unset `PINBOARD_TOKEN` and supply `PINBOARD_USERNAME` and `PINBOARD_PASSWORD` through the environment. The CLI gives the token precedence and saves no credentials to disk.

## Commands

Run `pinboard-cli --help` to list commands or `pinboard-cli posts add --help` for a command's options. Both `posts add` and `posts/add` work. Every command accepts `--format json` (default) or `--format xml`. Output goes to stdout. Errors go to stderr and set a nonzero exit status.

### Bookmarks

| Command | Purpose | Required flags | Optional flags |
| --- | --- | --- | --- |
| `posts update` | Get the last bookmark change time | | |
| `posts add` | Save or replace a bookmark | `--url`, `--description` | `--extended`, `--tags`, `--dt`, `--replace`, `--shared`, `--toread` |
| `posts delete` | Delete a bookmark | `--url` | |
| `posts get` | Find bookmarks by URL or day | | `--url`, `--dt`, `--tag`, `--meta` |
| `posts dates` | Count bookmarks by day | | `--tag` |
| `posts recent` | List the latest bookmarks | | `--tag`, `--count` (1 to 100) |
| `posts all` | Export all or part of your collection | | `--tag`, `--start`, `--results`, `--fromdt`, `--todt`, `--meta` |
| `posts suggest` | Get popular and recommended tags | `--url` | |

Pinboard calls the bookmark title `--description` and the longer text `--extended`. By default, saving a URL again replaces its bookmark. Visibility depends on your account settings. This example saves a private, unread bookmark and preserves any existing entry.

```sh
pinboard-cli posts add --url https://example.org --description 'Example' \
  --extended 'Read this later' --tags 'reading essays' \
  --shared no --replace no --toread yes
```

Use `--tags` for up to 100 tags when saving. Filter with `--tag` and up to three tags. Separate tags with spaces inside quotes. Use a UTC date for `posts get` and a UTC timestamp for `posts add` and `posts all`. To include change signatures, use `--meta yes` with `posts get` and `--meta 1` with `posts all`.

```sh
pinboard-cli posts get --dt 2025-01-01 --tag 'reading essays' --meta yes
pinboard-cli posts recent --count 20 --format xml
pinboard-cli posts all --fromdt 2025-01-01T00:00:00Z --todt 2026-01-01T00:00:00Z --start 0 --results 50
```

### Tags

| Command | Purpose | Required flags |
| --- | --- | --- |
| `tags get` | List tags and usage counts | |
| `tags rename` | Rename a tag or merge it into an existing tag | `--old`, `--new` |
| `tags delete` | Remove a tag from every bookmark that uses it | `--tag` |

### Notes and account

| Command | Purpose | Required flags |
| --- | --- | --- |
| `notes list` | List notes and their IDs | |
| `notes get` | Read an individual note | `--id` |
| `user secret` | Print the private RSS key | |
| `user api_token` | Print the API token | |

The [Pinboard v1 API](https://pinboard.in/api/) provides read-only access to notes. Both `user` commands print sensitive values. Keep them out of logs.

## Back up bookmarks

Run this in a private directory. The previous export stays in place if the request fails.

```sh
umask 077
pinboard-cli posts all > bookmarks.json.part && mv bookmarks.json.part bookmarks.json
```

This saves bookmark metadata. Article bodies and Pinboard notes are separate. Check `posts update` before repeating an export.

## Rate limits

Allow three seconds between requests per account, one minute between `posts recent` calls, and five minutes between `posts all` calls, including filtered exports. The CLI tracks deadlines across invocations in the user cache directory. Early calls exit with a suggested wait time. HTTP 429 responses extend the cooldown using Retry-After and exponential backoff. Check the account before retrying a write after a network failure.
