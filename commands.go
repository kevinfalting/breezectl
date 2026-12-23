package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type option struct {
	name, kind, help string
}

type operation struct {
	path, help, positional string
	options, required      []option
}

var (
	details    = option{"details", "1", "Include additional details"}
	eligible   = option{"eligible", "1", "Include check-in eligibility settings"}
	startDate  = option{"start", "date", "Start date (YYYY-MM-DD)"}
	endDate    = option{"end", "date", "End date (YYYY-MM-DD)"}
	actionName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,79}$`)
	digits     = regexp.MustCompile(`^[0-9]{1,18}$`)
)

var reads = map[string]operation{
	"check":   {path: "account/summary", help: "Verify the connection without displaying account data"},
	"account": {path: "account/summary", help: "Show account information and timezone"},
	"people": {path: "people", help: "List or filter people", options: []option{
		{"limit", "positive", "Page size (default 100)"}, {"offset", "nonnegative", "Number of people to skip"},
		details, {"tag", "id", "Filter by tag ID"}, {"filter-json", "object", "Breeze profile filter as a JSON object"},
	}},
	"person":         {path: "people", help: "Show a person", positional: "person_id", options: []option{details}},
	"profile-fields": {path: "profile", help: "List profile field definitions"},
	"tags":           {path: "tags/list_tags", help: "List tags", options: []option{{"folder-id", "id", "Filter by folder ID"}}},
	"tag-folders":    {path: "tags/list_folders", help: "List tag folders"},
	"events": {path: "events", help: "List event instances in a date range", options: []option{
		startDate, endDate, {"category-id", "nonnegative", "Calendar ID"},
		{"limit", "1000", "Maximum events (default 500, max 1000)"}, details, eligible,
	}},
	"event": {path: "events/list_event", help: "Show an event instance or its series schedule", positional: "instance_id", options: []option{
		details, eligible, {"schedule", "1", "Show instances in the same series"},
		{"schedule-direction", "before|after", "Schedule direction (before or after)"},
		{"schedule-limit", "100", "Maximum scheduled instances (max 100)"},
	}},
	"calendars": {path: "events/calendars/list", help: "List calendars"},
	"locations": {path: "events/locations", help: "List locations"},
	"attendance": {path: "events/attendance/list", help: "List attendance for an event instance", positional: "instance_id", options: []option{
		{"details", "true", "Include person details"},
		{"type", "person|anonymous", "Attendance type (person or anonymous)"},
	}},
	"eligible-people": {path: "events/attendance/eligible", help: "List eligible people for an event instance", positional: "instance_id"},
	"forms":           {path: "forms/list_forms", help: "List forms", options: []option{{"is-archived", "1", "List archived forms"}}},
	"form-fields":     {path: "forms/list_form_fields", help: "List fields for a form", positional: "form_id"},
	"form-entries":    {path: "forms/list_form_entries", help: "List entries for a form", positional: "form_id", options: []option{details}},
	"volunteers":      {path: "volunteers/list", help: "List volunteers for an event instance", positional: "instance_id"},
	"volunteer-roles": {path: "volunteers/list_roles", help: "List roles for an event instance", positional: "instance_id", options: []option{
		{"show-quantity", "1", "Include requested quantities"},
	}},
	"account-log": {path: "account/list_log", help: "Read the audit log for an action", positional: "action", options: []option{
		startDate, endDate, {"user-id", "id", "Filter by user ID"}, details,
		{"limit", "3000", "Maximum log entries (max 3000)"},
	}},
}

type request struct {
	Command string            `json:"command"`
	Params  map[string]string `json:"params"`
}

func queryName(opt option) string {
	return strings.ReplaceAll(opt.name, "-", "_")
}

func normalize(kind, value string) (string, bool) {
	switch kind {
	case "nonempty":
		return value, strings.TrimSpace(value) != ""
	case "text":
		return value, true
	case "decimal":
		return value, decimalPattern.MatchString(value)
	case "array":
		var array []json.RawMessage
		return value, json.Unmarshal([]byte(value), &array) == nil && array != nil
	case "object":
		var object map[string]json.RawMessage
		if err := json.Unmarshal([]byte(value), &object); err != nil || object == nil {
			return "", false
		}
		// Breeze's tag filter expects a space after the colon.
		data, err := json.MarshalIndent(object, "", "")
		return strings.ReplaceAll(string(data), "\n", ""), err == nil
	case "date":
		parsed, err := time.Parse(time.DateOnly, value)
		return value, err == nil && parsed.Format(time.DateOnly) == value
	case "action":
		return value, actionName.MatchString(value)
	case "1", "true":
		return value, value == kind
	}
	if strings.Contains(kind, "|") {
		for choice := range strings.SplitSeq(kind, "|") {
			if choice == value {
				return value, true
			}
		}
		return "", false
	}
	if !digits.MatchString(value) {
		return "", false
	}
	number, _ := strconv.ParseInt(value, 10, 64)
	switch kind {
	case "id", "positive":
		return value, number > 0
	case "nonnegative":
		return value, true
	default:
		limit, err := strconv.ParseInt(kind, 10, 64)
		return value, err == nil && number > 0 && number <= limit
	}
}

func findOperation(name string) (op operation, write, found bool) {
	if op, found = reads[name]; found {
		return op, false, true
	}
	op, found = writes[name]
	return op, found, found
}

func route(req request, allowWrites bool) (string, error) {
	op, write, found := findOperation(req.Command)
	if !found {
		return "", errors.New("unknown operation")
	}
	if write && !allowWrites {
		return "", errors.New("Breeze relay is read-only. Restart it with breezectl serve --rw SUBDOMAIN to enable writes")
	}
	if req.Params == nil {
		return "", errors.New("missing operation parameters")
	}
	allowed := make(map[string]string)
	for _, opt := range slices.Concat(op.required, op.options) {
		allowed[queryName(opt)] = opt.kind
	}
	for _, opt := range op.required {
		if _, present := req.Params[queryName(opt)]; !present {
			return "", fmt.Errorf("--%s is required", opt.name)
		}
	}
	if op.positional != "" {
		kind := "id"
		if op.positional == "action" {
			kind = "action"
		}
		allowed[op.positional] = kind
		if _, present := req.Params[op.positional]; !present {
			return "", fmt.Errorf("%s is required", op.positional)
		}
	}
	query := make(url.Values)
	for name, value := range req.Params {
		kind, allowed := allowed[name]
		if !allowed {
			return "", errors.New("unknown parameter for this operation")
		}
		normalized, valid := normalize(kind, value)
		if !valid {
			return "", fmt.Errorf("invalid value for %s", name)
		}
		query.Set(name, normalized)
	}
	start, end := query.Get("start"), query.Get("end")
	if req.Command == "events" && (start == "" || end == "") {
		return "", errors.New("events requires --start and --end")
	}
	if start != "" && end != "" && start > end {
		return "", errors.New("--start must be on or before --end")
	}
	if (query.Has("schedule_direction") || query.Has("schedule_limit")) && !query.Has("schedule") {
		return "", errors.New("schedule options require --schedule")
	}
	if tag := query.Get("tag"); tag != "" {
		if query.Has("filter_json") {
			return "", errors.New("use either --tag or --filter-json")
		}
		query.Set("filter_json", fmt.Sprintf(`{"tag_contains": "y_%s"}`, tag))
		query.Del("tag")
	}
	path := "/api/" + op.path
	switch req.Command {
	case "person":
		path += "/" + query.Get("person_id")
		query.Del("person_id")
		setDefault(query, "details", "0")
	case "people":
		setDefault(query, "limit", "100")
	case "events":
		setDefault(query, "limit", "500")
	}
	if encoded := query.Encode(); encoded != "" {
		path += "?" + strings.ReplaceAll(encoded, "+", "%20")
	}
	return path, nil
}

func setDefault(query url.Values, name, value string) {
	if !query.Has(name) {
		query.Set(name, value)
	}
}
