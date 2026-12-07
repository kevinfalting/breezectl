# breezectl

A read-only Go CLI for querying a church’s Breeze ChMS account from the local workspace. It uses the Go standard library and requires Go 1.25 or newer to build. The relay and CLI run on the same Mac or Linux machine under the same user account.

## Connect

Build from this directory.

```sh
go build -o bin/breezectl .
```

In your own Terminal, start the relay with the part of your church URL before `.breezechms.com`.

```sh
./bin/breezectl serve YOUR_SUBDOMAIN
```

Enter the API key at the hidden prompt. Account owners can find it under **Manage Account → API Key**. The relay verifies the account and prints **Breeze connected**. Leave that terminal open while using the CLI. Press Ctrl+C to stop the relay.

In another terminal, or from the agent’s managed shell, verify the connection.

```sh
./bin/breezectl check
```

The relay holds the key in memory for the session. The CLI sends only an operation name and query parameters through a private directory in `/tmp`. Replies travel through named pipes. Breeze remains the only network destination. The local relay permits the same OS user to run the supported reads while it is open. The Breeze account key itself has broader access.

## Run queries

```sh
./bin/breezectl --help
./bin/breezectl people --limit 25
./bin/breezectl people --tag 123 --limit 100 --offset 100
./bin/breezectl person 12345 --details
./bin/breezectl events --start 2026-12-01 --end 2026-12-31
./bin/breezectl attendance 34567 --count
./bin/breezectl attendance 34567 --type anonymous
./bin/breezectl account-log person_updated --start 2026-12-01 --end 2026-12-31
```

- Commands return JSON. `--count` counts the array returned by the current request. For people, use `--limit` and `--offset` to page through the results. The default page contains up to 100 people.
- Use `profile-fields` to look up custom field IDs for `people --filter-json '{"FIELD_ID":"VALUE"}'`. The `--tag` option applies Breeze’s documented `y_` formatting.
- Events require an explicit date range. The default limit is 500 and the maximum is 1,000. Split a range into smaller windows if a query reaches its limit. Breeze may cache event responses for up to 15 minutes. Attendance and volunteer commands take the event **instance ID** returned by `events`. For attendance, use the default person records or query anonymous headcounts separately.
- Profile details, form responses, and attendance person details use explicit `--details` flags. Calendar responses omit feed URLs and embed keys.
- Other commands cover tags, folders, calendars, locations, form metadata and entries, volunteer roles, account information, and the account audit log. Giving records and a standalone family lookup are outside the supported routes because the public reference does not document those read operations.

## API and reuse research

Breeze uses an `Api-Key` header on the church’s own HTTPS subdomain. Some write operations also use GET, so the relay validates the operation name and parameters against a fixed read allowlist. It rejects redirects and spaces requests by at least 3.5 seconds for Breeze’s documented limit of 20 requests per minute. [Breeze API reference](https://app.breezechms.com/api) · [Breeze developer support](https://support.breezechms.com/hc/en-us/articles/360001324153-API-Advanced-Custom-Development) · [Breeze tag filtering](https://support.breezechms.com/hc/en-us/articles/32328535056663-Filtering-by-Tags-in-the-Breeze-API-using-filter-json)

Existing PHP, Python, and Node wrappers expose general API access or mutation methods. The CLI uses the official routes directly so the process with the key only handles the documented reads listed in its help. The community API index also lists endpoints beyond the public reference. [Breeze PHP wrapper](https://github.com/BreezeChMS/breeze-api-v1) · [Python package](https://pypi.org/project/breeze-chms-api/) · [Notebird Node wrapper](https://github.com/Notebird-App/breeze-chms) · [Community API index](https://apis.io/providers/breeze-chms/)

A hosted MCP connector also exists. Its sign-in asks for the Breeze key and its tools include writes. [UsefulAPI connector](https://usefulapi.io/breeze-chms/)

Run the local routing, credential, and relay tests with `go test ./...`.
