---
name: breeze-chms
description: Use breezectl, this repository's Breeze ChMS CLI, to look up church records, investigate activity, and answer questions or compile reports from live Breeze data.
---

# Breeze ChMS

## Connect

Run commands from the repository root. Use the existing `./bin/breezectl` binary or build it with `mkdir -p bin && go build -o bin/breezectl .`. See [README.md](../../README.md) for prerequisites and CLI examples.

Run `./bin/breezectl check` when the connection is uncertain. If there is no relay, the user starts `./bin/breezectl serve YOUR_SUBDOMAIN` in their own Terminal, enters the API key at the hidden prompt, and leaves the relay open. Use the CLI for subsequent reads. The key stays in the user's relay process and belongs only in the hidden prompt.

The relay starts in read-only mode. To enable write commands for a session, the user starts the relay with `./bin/breezectl serve --rw YOUR_SUBDOMAIN`. Use write commands when the user requests a Breeze change. See the [README](../../README.md) for examples.

## Query

Use `./bin/breezectl --help` and `./bin/breezectl <command> --help` for supported commands and flags. Commands return JSON. For shell pipelines, use `set -o pipefail` and filter with `jq` to keep tool output focused on the requested records.

- **People and households.** Identify the person via `people`, paging with `--limit` and `--offset` as needed. Use the Breeze person ID for joins. `person ID --details` includes available household relationships and custom field values. Match custom keys to `profile-fields` by `field_id`. A blank profile field can coexist with a value in a form submission.
- **Tags and history.** Verify current membership with `people --tag TAG_ID`. For historical activity, `account-log tag_assign --details`, `account-log tag_unassign --details`, and `account-log person_updated --details` can show changes. Audit payloads can contain nested JSON strings. Match exact IDs and use the tag catalog or tag audit events for names. A tag absent from the current catalog can still appear in historical events or filter results.
- **Forms.** Find form IDs with `forms` and `forms --is-archived`. Use `form-entries FORM_ID --details` for responses and `form-fields FORM_ID` to map response keys and choices to labels. Some submissions have a null `person_id`. When needed, corroborate them with identifying answers already known from the profile or other linked records. Treat identifying mentions separately from submissions by the person. If Breeze fails to return detailed entries for an empty form, the CLI confirms the regular entry list before returning `[]`. A pledge submission records a commitment. Payments require separate evidence.
- **Events and attendance.** Use `events --start YYYY-MM-DD --end YYYY-MM-DD` and pass the returned instance `id` to `attendance` or `volunteers`. The `event_id` identifies the series. Person check-ins and anonymous headcounts are separate reads. Report which dates and event instances you checked when you summarize attendance or volunteering.

`--count` counts the array returned by one request. Separate pages or narrower date windows may be needed for a full count. The relay spaces API requests by at least 3.5 seconds. Event listings may be cached for up to 15 minutes.

Cite the Breeze record, form, audit action, or event in the answer. Distinguish profile fields, historical changes, and what a person reported in a form. Mention queries that failed or dates you could not cover when they affect the conclusion.
