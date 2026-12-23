package main

import "regexp"

var (
	decimalPattern = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)
	nameOption     = option{"name", "nonempty", "Name"}
	personID       = option{"person-id", "id", "Breeze person ID"}
	fieldsJSON     = option{"fields-json", "array", "JSON array of Breeze profile field updates"}
	peopleIDs      = option{"people-ids-json", "array", "JSON array of Breeze person IDs"}
)

var writes = map[string]operation{
	"add-person": {
		path: "people/add", help: "Create a person",
		required: []option{{"first", "nonempty", "First name"}, {"last", "nonempty", "Last name"}},
		options:  []option{fieldsJSON},
	},
	"update-person": {
		path: "people/update", help: "Update a person's profile fields", positional: "person_id",
		required: []option{fieldsJSON},
	},
	"delete-person": {path: "people/delete", help: "Delete a person", positional: "person_id"},

	"add-tag": {
		path: "tags/add_tag", help: "Create a tag",
		required: []option{nameOption},
		options:  []option{{"folder-id", "nonnegative", "Destination tag folder ID"}},
	},
	"add-tag-folder": {
		path: "tags/add_tag_folder", help: "Create a tag folder",
		required: []option{nameOption},
		options:  []option{{"parent-id", "nonnegative", "Parent tag folder ID"}},
	},
	"delete-tag":        {path: "tags/delete_tag", help: "Delete a tag", positional: "tag_id"},
	"delete-tag-folder": {path: "tags/delete_tag_folder", help: "Delete a tag folder", positional: "folder_id"},
	"assign-tag": {
		path: "tags/assign", help: "Assign a tag to a person", positional: "tag_id",
		required: []option{personID},
	},
	"unassign-tag": {
		path: "tags/unassign", help: "Remove a tag from a person", positional: "tag_id",
		required: []option{personID},
	},

	"add-event": {
		path: "events/add", help: "Create an event instance",
		required: []option{nameOption, {"starts-on", "nonnegative", "Start time as a Unix timestamp in seconds"}},
		options: []option{
			{"ends-on", "nonnegative", "End time as a Unix timestamp in seconds"},
			{"all-day", "1", "Create an all-day event"},
			{"description", "text", "Event description (HTML accepted)"},
			{"category-id", "nonnegative", "Calendar ID"},
			{"calendar-id", "nonnegative", "Calendar ID (deprecated API alias)"},
			{"event-id", "id", "Existing event series ID"},
		},
	},
	"delete-event": {path: "events/delete", help: "Delete an event instance", positional: "instance_id"},
	"add-attendance": {
		path: "events/attendance/add", help: "Record a check-in or check-out", positional: "instance_id",
		required: []option{personID},
		options:  []option{{"direction", "in|out", "Check in or out (default in)"}},
	},
	"remove-attendance": {
		path: "events/attendance/delete", help: "Remove a person's attendance record", positional: "instance_id",
		required: []option{personID},
	},

	"remove-form-entry": {path: "forms/remove_form_entry", help: "Remove a form entry", positional: "entry_id"},

	"add-volunteer": {
		path: "volunteers/add", help: "Schedule a volunteer", positional: "instance_id",
		required: []option{personID},
	},
	"remove-volunteer": {
		path: "volunteers/remove", help: "Unschedule a volunteer", positional: "instance_id",
		required: []option{personID},
	},
	"update-volunteer": {
		path: "volunteers/update", help: "Replace a volunteer's role assignments", positional: "instance_id",
		required: []option{personID},
		options:  []option{{"role-ids-json", "array", "JSON array of role IDs (omit or use [] to clear roles)"}},
	},
	"add-volunteer-role": {
		path: "volunteers/add_role", help: "Add a volunteer role to an event or series", positional: "instance_id",
		required: []option{nameOption, {"quantity", "nonnegative", "Number of volunteers needed"}},
	},
	"remove-volunteer-role": {
		path: "volunteers/remove_role", help: "Remove a volunteer role from an event or series", positional: "instance_id",
		required: []option{{"role-id", "id", "Volunteer role ID"}},
	},

	"create-family": {
		path: "families/create", help: "Link people into a new family",
		required: []option{peopleIDs},
	},
	"destroy-family": {
		path: "families/destroy", help: "Unlink all members of the specified people's families",
		required: []option{peopleIDs},
	},
	"add-to-family": {
		path: "families/add", help: "Link people to an existing family", positional: "target_person_id",
		required: []option{peopleIDs},
	},
	"remove-from-family": {
		path: "families/remove", help: "Unlink the specified people from their families",
		required: []option{peopleIDs},
	},

	"add-contribution": {
		path: "giving/add", help: "Record an already processed contribution",
		required: []option{
			{"date", "date", "Contribution date (YYYY-MM-DD)"},
			{"person-json", "object", "JSON object with donor information"},
			{"uid", "nonempty", "Donor ID in the external giving platform"},
			{"processor", "nonempty", "External payment processor"},
			{"method", "nonempty", "Payment method"},
			{"funds-json", "array", "JSON array of fund names and allocated amounts"},
			{"amount", "decimal", "Total contribution amount"},
			{"group", "nonempty", "Batch grouping identifier"},
			{"batch-name", "nonempty", "Batch name"},
		},
	},
}
