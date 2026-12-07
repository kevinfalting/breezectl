package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type option struct {
	name, kind, help string
}

type operation struct {
	path, help, positional string
	options                []option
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
	"check":   {"account/summary", "Verify the connection without displaying account data", "", nil},
	"account": {"account/summary", "Show account information and timezone", "", nil},
	"people": {"people", "List or filter people", "", []option{
		{"limit", "positive", "Page size (default 100)"}, {"offset", "nonnegative", "Number of people to skip"},
		details, {"tag", "id", "Filter by tag ID"}, {"filter-json", "object", "Breeze profile filter as a JSON object"},
	}},
	"person":         {"people", "Show a person", "person_id", []option{details}},
	"profile-fields": {"profile", "List profile field definitions", "", nil},
	"tags":           {"tags/list_tags", "List tags", "", []option{{"folder-id", "id", "Filter by folder ID"}}},
	"tag-folders":    {"tags/list_folders", "List tag folders", "", nil},
	"events": {"events", "List event instances in a date range", "", []option{
		startDate, endDate, {"category-id", "nonnegative", "Calendar ID"},
		{"limit", "1000", "Maximum events (default 500, max 1000)"}, details, eligible,
	}},
	"event": {"events/list_event", "Show an event instance or its series schedule", "instance_id", []option{
		details, eligible, {"schedule", "1", "Show instances in the same series"},
		{"schedule-direction", "before|after", "Schedule direction (before or after)"},
		{"schedule-limit", "100", "Maximum scheduled instances (max 100)"},
	}},
	"calendars": {"events/calendars/list", "List calendars", "", nil},
	"locations": {"events/locations", "List locations", "", nil},
	"attendance": {"events/attendance/list", "List attendance for an event instance", "instance_id", []option{
		{"details", "true", "Include person details"},
		{"type", "person|anonymous", "Attendance type (person or anonymous)"},
	}},
	"eligible-people": {"events/attendance/eligible", "List eligible people for an event instance", "instance_id", nil},
	"forms":           {"forms/list_forms", "List forms", "", []option{{"is-archived", "1", "List archived forms"}}},
	"form-fields":     {"forms/list_form_fields", "List fields for a form", "form_id", nil},
	"form-entries":    {"forms/list_form_entries", "List entries for a form", "form_id", []option{details}},
	"volunteers":      {"volunteers/list", "List volunteers for an event instance", "instance_id", nil},
	"volunteer-roles": {"volunteers/list_roles", "List roles for an event instance", "instance_id", []option{
		{"show-quantity", "1", "Include requested quantities"},
	}},
	"account-log": {"account/list_log", "Read the audit log for an action", "action", []option{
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

func route(req request) (string, error) {
	op, ok := reads[req.Command]
	if !ok || req.Params == nil {
		return "", errors.New("unknown read operation")
	}
	allowed := make(map[string]string)
	for _, opt := range op.options {
		allowed[queryName(opt)] = opt.kind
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
