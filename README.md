# go-forms

A single-binary form endpoint. Point an HTML form or a `fetch` call at it, and it stores each submission on your own disk with a timestamp. You read them back as JSON or CSV with a token only you know.

This is the Go version of [blood-forms](https://github.com/coreyhaines31/blood-forms), with the same routes, settings, storage format and answers. There is also a Rust version, [`rust-forms`](https://github.com/coreyhaines31/rust-forms).

It uses only the Go standard library and builds to one binary of about 10 MB.

## What it does

- `POST /submit` accepts `application/x-www-form-urlencoded` (a plain HTML form) or `application/json` (a JSON object).
- Each submission is appended as one line of JSON to a local file, with the time it arrived. A submission that fills the hidden `_honeypot` field gets the normal answer but is not stored (see [Spam trap](#spam-trap)).
- It answers `201` with `{"ok":true,"received_at":"..."}`. If you set a thank-you URL, browser form posts get a `303` redirect to it instead. JSON posts always get JSON.
- `GET /submissions` returns every stored submission as a JSON array, but only with `Authorization: Bearer <FORMS_TOKEN>`.
- `GET /submissions.json` and `GET /submissions.csv` download them as a JSON or CSV file, with the same token.
- If you turn it on, each stored submission also sends you an email through [PostShiba](https://postshiba.com). It's off by default.
- `GET /` answers `go-forms ok` for health checks.

What it does not do: no accounts, no hosted service, no analytics, and no tracking pixels. It contacts no other server unless you turn on the email notice, and then only PostShiba's API.

## Safety

- Bodies larger than `FORMS_MAX_BODY` (64 KiB by default) are refused with `413`. A body that declares a larger `Content-Length` is refused before it is read, and any other body is cut off at the limit.
- Submitted content is only ever parsed as data and written back out as escaped JSON strings. It is never run, never rendered as HTML, and never used as a file path. JSON bodies are re-encoded from their parsed form, so the raw text you were sent is not passed through.
- Every response carries `X-Content-Type-Options: nosniff`. Listings are served as `application/json`, and CSV exports as `text/csv` with spreadsheet formulas neutralized.
- The listing token is compared in constant time. With no token set, listing is off (`403`).
- The redirect target comes only from your configuration, never from the submission, so the endpoint can't be used as an open redirect.
- The data file is created readable only by its owner (mode `0600`).
- By default it listens on `127.0.0.1` only.

Bad requests get a JSON error such as `{"ok":false,"error":"body is not valid JSON"}`: `400` for malformed JSON, a non-object JSON body, an empty submission or a body that isn't UTF-8; `413` for a body over the limit; `415` for other content types; `405` for the wrong method; `404` for an unknown path; `401` for a missing or wrong token.

## Build

You need Go 1.24 or newer. There are no other dependencies.

```sh
git clone https://github.com/coreyhaines31/go-forms && cd go-forms
go test ./...                          # run the tests
go build -o ./go-forms ./cmd/go-forms  # build the binary
```

Or install it straight into `$(go env GOPATH)/bin`:

```sh
go install github.com/coreyhaines31/go-forms/cmd/go-forms@latest
```

## Run

```sh
FORMS_TOKEN="$(openssl rand -hex 24)" \
FORMS_REDIRECT_URL="https://example.com/thanks" \
./go-forms
```

It prints one line to stderr when it is ready:

```text
go-forms: listening on http://127.0.0.1:8080 (data: submissions.jsonl, listing: on, email: off)
```

| Variable | Default | Meaning |
|---|---|---|
| `FORMS_TOKEN` | unset (listing off) | Bearer token for `GET /submissions` and the exports |
| `FORMS_DATA` | `submissions.jsonl` | File that stores submissions, one JSON object per line |
| `FORMS_REDIRECT_URL` | unset (answer JSON) | Where form posts go after they're stored; must start with `https://`, `http://` or `/` |
| `FORMS_MAX_BODY` | `65536` | Largest accepted body, in bytes |
| `FORMS_PORT` | `8080` | Port to listen on |
| `FORMS_HOST` | `127.0.0.1` | `127.0.0.1`, or `0.0.0.0` to listen on every interface (for a container or behind a proxy) |
| `FORMS_POSTSHIBA_KEY` | unset (email off) | PostShiba API key for the email notice; needs `FORMS_NOTIFY_TO` |
| `FORMS_NOTIFY_TO` | unset (email off) | Who gets the email notice; one address or several separated by commas |
| `FORMS_NOTIFY_FROM` | unset (PostShiba picks `hello@` your domain) | Sender of the email notice, on a domain verified in PostShiba |

It stops cleanly on Ctrl-C or `SIGTERM`, finishing requests in flight. It speaks plain HTTP, so put it behind a proxy that terminates TLS if it's reachable from the internet.

Exit codes: `0` after a clean stop, `1` when it can't listen (for example, the port is taken), and `2` for a bad setting, with the reason on stderr:

```text
$ FORMS_HOST=10.0.0.1 ./go-forms
go-forms: FORMS_HOST must be 127.0.0.1 or 0.0.0.0
```

### Send it a form

```html
<form action="http://127.0.0.1:8080/submit" method="post">
  <input name="email" type="email" required>
  <textarea name="message"></textarea>
  <button>Send</button>
</form>
```

Or from a script:

```sh
curl -X POST http://127.0.0.1:8080/submit -d 'email=ada@example.com' -d 'message=hello'
curl -X POST http://127.0.0.1:8080/submit -H 'Content-Type: application/json' \
  -d '{"email":"bob@example.com","plan":"pro"}'
```

```json
{"ok":true,"received_at":"2026-12-27T01:16:10.774960729Z"}
```

### Read your submissions

```sh
curl -H "Authorization: Bearer $FORMS_TOKEN" http://127.0.0.1:8080/submissions
```

```json
[
  {"received_at":"2026-12-27T01:16:10.774960729Z","kind":"form","fields":{"email":"ada@example.com","message":"hello"}},
  {"received_at":"2026-12-27T01:16:10.783016169Z","kind":"json","fields":{"email":"bob@example.com","plan":"pro"}}
]
```

Form fields are always strings. A repeated form field appears as a repeated key, in the order it was sent. JSON values keep their types, and object keys keep their order.

### Export them

Two more routes download the same submissions as a file, with the same token:

```sh
curl -OJ -H "Authorization: Bearer $FORMS_TOKEN" http://127.0.0.1:8080/submissions.json
curl -OJ -H "Authorization: Bearer $FORMS_TOKEN" http://127.0.0.1:8080/submissions.csv
```

`submissions.json` is the JSON array above. `submissions.csv` has the columns `received_at`, `kind`, then one per field name in the order it first appears:

```csv
"received_at","kind","email","message","plan"
"2026-12-27T01:16:10.774960729Z","form","ada@example.com","hello",""
"2026-12-27T01:16:10.783016169Z","json","bob@example.com","","pro"
```

Every cell is quoted, and lines end in CRLF. A repeated form field's values share one cell, one per line. Non-string JSON values are written as JSON text. A field name or string value that starts with `=`, `+`, `-`, `@`, a tab or a carriage return gets a leading `'`, so a spreadsheet shows it as text instead of running it as a formula.

### Spam trap

Add a hidden field named `_honeypot` to your form. People don't see it, so they leave it empty, but many bots fill in every field:

```html
<input name="_honeypot" type="text" tabindex="-1" autocomplete="off"
       style="position:absolute;left:-9999px" aria-hidden="true">
```

If `_honeypot` has a value (anything other than blanks, or `null` in JSON), go-forms answers with the usual success (`201`, or the `303` redirect) but stores nothing, so a bot can't tell it was caught. The `_honeypot` field itself is never stored, even when empty. Only a top-level field counts.

### Email notice

go-forms can email you each stored submission through [PostShiba's HTTP API](https://postshiba.com/docs/send-with-http). It is off unless you set both `FORMS_POSTSHIBA_KEY` and `FORMS_NOTIFY_TO`; setting only one of them stops it at startup. You need a PostShiba account with a verified sending domain. A **Send only** API key is enough.

```sh
FORMS_TOKEN="$(openssl rand -hex 24)" \
FORMS_POSTSHIBA_KEY="your Send only key" \
FORMS_NOTIFY_TO="you@example.com" \
FORMS_NOTIFY_FROM="forms@mail.example.com" \
./go-forms
```

The email is plain text with the subject "New form submission", the time it arrived, and one `name: value` line per field. It is sent after the submission is stored, and never for a submission caught by the spam trap. The sender's answer waits for PostShiba, for up to 10 seconds. If the send fails, the submission is still stored and answered as usual, and go-forms prints one line to stderr (without the key or the submission). It doesn't retry or follow redirects.

The key travels to PostShiba over Go's standard `crypto/tls`, checked against the system's trusted certificates.

## Use it as a library

The root package, `github.com/coreyhaines31/go-forms` (package `forms`), holds everything the command uses. `forms.New(settings)` returns an `http.Handler`, so you can mount the endpoint in your own server:

```go
settings := forms.DefaultSettings()
settings.Token = os.Getenv("FORMS_TOKEN")
http.ListenAndServe("127.0.0.1:8080", forms.New(settings))
```

`ParseFields`, `RecordLine`, `ListJSON`, `ListCSV` and `NoticeJSON` are exported too, for reading or writing the same file format.

## Code

- `forms.go` turns a request body into the stored JSON line, and stored lines into the JSON and CSV listings.
- `json.go` re-encodes JSON while keeping key order and repeated keys, which `encoding/json` maps don't.
- `app.go` holds the routes, as an `http.Handler`.
- `notify.go` builds and sends the optional PostShiba email notice.
- `settings.go` reads the `FORMS_*` settings.
- `cmd/go-forms` runs the server and stops it on a signal.
- The `*_test.go` files run every route against a real server on a loopback port (`127.0.0.1:0`), with a fixed clock, a temporary data file and a loopback stand-in for PostShiba, so `go test` needs no internet or API key. `cmd/go-forms` also builds the binary and runs it end to end, including a stop on `SIGTERM`.

## Limits of v1

- One process, one file. Submissions are appended to a single JSON Lines file with no rotation, compaction or deletion route; edit or truncate the file yourself while it's stopped.
- Listing reads the whole file into memory, so it suits thousands of submissions, not millions.
- No TLS of its own, no CORS headers, no rate limiting and no CAPTCHA beyond the honeypot. Put it behind a proxy for those.
- No `multipart/form-data`, so no file uploads.
- The email notice is sent once, in the request, with no queue or retry.

## License

MIT. See [LICENSE](LICENSE).

## See also

This is a tiny self-hosted form endpoint, like [Endpoint Forms](https://endpointforms.com). It is not the hosted Endpoint Forms service.

## Other Go primitives

Other small open-source tools in the same set of Go primitives:

- [go-analytics](https://github.com/coreyhaines31/go-analytics): a small self-hosted collector for pageviews and custom events
- [go-seo-crawler](https://github.com/coreyhaines31/go-seo-crawler): crawls a site and reports SEO problems
- [go-links](https://github.com/coreyhaines31/go-links): a short-link and UTM redirector with click reports
- [go-email-verifier](https://github.com/coreyhaines31/go-email-verifier): checks whether an email address can receive mail
- [go-sitemap](https://github.com/coreyhaines31/go-sitemap): checks sitemaps and robots.txt, and generates sitemaps
- [go-structured-data](https://github.com/coreyhaines31/go-structured-data): checks a page's JSON-LD structured data
- [go-og-image](https://github.com/coreyhaines31/go-og-image): writes 1200x630 Open Graph PNG images
- [go-link-preview](https://github.com/coreyhaines31/go-link-preview): reads a page's title, description, and Open Graph and Twitter tags
- [go-uptime](https://github.com/coreyhaines31/go-uptime): checks a site's status, response time, and TLS certificate expiry
- [go-webhooks](https://github.com/coreyhaines31/go-webhooks): stores incoming webhooks and forwards them with retries
- [go-invoice](https://github.com/coreyhaines31/go-invoice): renders an invoice PDF from JSON
- [go-email-auth](https://github.com/coreyhaines31/go-email-auth): checks a domain's SPF, DMARC, and DKIM records
- [go-llms-txt](https://github.com/coreyhaines31/go-llms-txt): checks that a site's llms.txt exists and has the usual shape
