package main

import (
	"fmt"
	"strings"
	"time"
)

// issueExplanation turns an issue document into text an operator can act on:
// what the check found (Finding, from the issue's own data), what that means
// and what to do about it.
type issueExplanation struct {
	Title   string
	Finding string
	Meaning string
	Action  string
}

func listText(v any) string {
	switch list := v.(type) {
	case []any:
		parts := make([]string, 0, len(list))
		for _, item := range list {
			parts = append(parts, fmt.Sprint(item))
		}
		return strings.Join(parts, ", ")
	case []string:
		return strings.Join(list, ", ")
	case nil:
		return ""
	}
	return fmt.Sprint(v)
}

// issueAge describes how long ago a timestamp was, e.g. "3 h 20 min ago".
func issueAge(value any, now time.Time) string {
	t, err := time.Parse(time.RFC3339Nano, fmt.Sprint(value))
	if err != nil {
		return ""
	}
	return agoText(now.Sub(t))
}

func agoText(d time.Duration) string {
	future := d < 0
	if future {
		d = -d
	}
	var text string
	switch {
	case d < time.Minute:
		text = fmt.Sprintf("%d s", int(d.Seconds()))
	case d < time.Hour:
		text = fmt.Sprintf("%d min", int(d.Minutes()))
	case d < 48*time.Hour:
		text = fmt.Sprintf("%d h %d min", int(d.Hours()), int(d.Minutes())%60)
	default:
		text = fmt.Sprintf("%d days", int(d.Hours()/24))
	}
	if future {
		return "in " + text
	}
	return text + " ago"
}

func timeText(value any) string {
	if t, err := time.Parse(time.RFC3339Nano, fmt.Sprint(value)); err == nil {
		return t.Local().Format("2006-01-02 15:04:05")
	}
	return fmt.Sprint(value)
}

func explainIssue(doc map[string]any) issueExplanation {
	return explainIssueAt(doc, time.Now())
}

func explainIssueAt(doc map[string]any, now time.Time) issueExplanation {
	kind := fmt.Sprint(doc["type"])
	has := func(key string) bool { return doc[key] != nil && doc[key] != "" }
	switch kind {
	case "missing_historic":
		return issueExplanation{
			Title:   "Not decided whether to store",
			Finding: "The metric has no historic flag.",
			Meaning: "Nobody has decided yet whether this metric is stored in a database or only used live.",
			Action:  "Metrics → Undecided → select it (or all of its source) → Store in database…, or More → Mark live-only.",
		}
	case "missing_metadata":
		missing := listText(doc["missing_metadata"])
		e := issueExplanation{
			Title:   "Metadata incomplete",
			Finding: "Missing: " + missing + ".",
			Meaning: "The source declared the metric without these fields, so dashboards and alerts cannot show or filter by them.",
			Action:  "Metadata belongs to the source: open the metric → find in configuration (or More → Edit at source), add the fields and reconfigure the source.",
		}
		if strings.Contains(missing, "source") {
			e.Meaning = "No client declares this metric any more, or it was declared without a source. It may be a leftover of a removed source."
			e.Action = "Check whether a source still produces it (Trace dependencies). If not, archive it or delete its metadata."
		}
		return e
	case "invalid_name":
		return issueExplanation{
			Title:   "Invalid metric name",
			Finding: "The name does not match the naming rules.",
			Meaning: "Names must be at least two non-empty dot-separated components, starting with a letter, hyphens only inside a component, at most 255 bytes, without `*`, `#`, `/`, `%`, `?` or whitespace (RabbitMQ routing key rules). Other tools may reject or mangle such names.",
			Action:  "Change the name in the producing source's configuration. Renaming creates a new metric; the old one stays until archived.",
		}
	case "missing_taxonomy":
		return issueExplanation{
			Title:   "Required fields missing",
			Finding: "Missing: " + listText(doc["missing_fields"]) + ".",
			Meaning: "These fields are required (WIZARD_REQUIRED_FIELDS), typically site, room or rack, so the metric cannot be found by them.",
			Action:  "Set the fields in the producing source's configuration and reconfigure it (Metadata quality shows how many metrics are affected).",
		}
	case "timeout":
		return issueExplanation{
			Title:   "History did not answer",
			Finding: "The newest value could not be read within 30 s.",
			Meaning: "The database that stores the metric is overloaded, down or not subscribed.",
			Action:  "Check the database client (Clients → db-…: answering? backlog issue?) and its log.",
		}
	case "errored":
		return issueExplanation{
			Title:   "History returned an error",
			Finding: "Error: " + fmt.Sprint(doc["error"]),
			Meaning: "The database could not deliver the newest value of this metric.",
			Action:  "Check the database log for this metric; a corrupted or missing file is the usual cause.",
		}
	case "no_value":
		return issueExplanation{
			Title:   "No value stored",
			Finding: "The history has no value for this metric at all.",
			Meaning: "The metric is configured for storage, but nothing was written yet.",
			Action:  "Use Trace dependencies: is the source answering and does the database consume the metric? Newly stored metrics need the first data point.",
		}
	case "stale":
		e := issueExplanation{
			Title:   "No recent data",
			Finding: "Newest value is from " + timeText(doc["last_timestamp"]) + " (" + issueAge(doc["last_timestamp"], now) + ").",
			Meaning: "The metric stopped delivering although it is not archived: the source is down, lost its sensor, or stopped sending this metric.",
			Action:  "Trace dependencies shows whether the source (or a combinator input) is the problem. If the metric is gone for good, archive it.",
		}
		if truthyValue(doc["stale_confirmed"]) {
			e.Finding += " Confirmed by two consecutive scans."
		}
		return e
	case "serious_clock_error":
		finding := "Newest value is dated " + timeText(doc["last_timestamp"]) + ", " + fmt.Sprint(doc["ahead_seconds"]) + " s ahead of the wizard's clock at the check."
		if !has("ahead_seconds") {
			finding = "Newest value is dated " + timeText(doc["last_timestamp"]) + " (" + issueAge(doc["last_timestamp"], now) + ")."
		}
		return issueExplanation{
			Title:   "Timestamp in the future",
			Finding: finding,
			Meaning: "Either the clock of the host producing the metric runs ahead, or the clock of the wizard's host runs behind (differences below a minute are tolerated). Wrong clocks also break stale detection and history queries.",
			Action:  "Compare the clocks of the source's host and the wizard's host and fix the time synchronisation (NTP) of the one that is off.",
		}
	case "undead":
		return issueExplanation{
			Title:   "Archived, but still sending",
			Finding: "Archived at " + timeText(doc["archived"]) + ", newest value " + timeText(doc["last_timestamp"]) + ".",
			Meaning: "The metric was archived as gone, but a source still produces data for it.",
			Action:  "Stop the producer or its metric, or unarchive the metric.",
		}
	case "rate_mismatch":
		// numbers come back from the issue database as json.Number
		declared := numberOr(doc["declared_rate"], 0)
		measured := numberOr(doc["measured_rate"], 0)
		e := issueExplanation{
			Title:   "Sampling rate differs from the metadata",
			Finding: fmt.Sprintf("Declared %s, measured %s; %v samples in the last %s.", rateText(declared), rateText(measured), doc["samples"], periodText(numberOr(doc["window_seconds"], 0))),
			Meaning: "The source delivers values at a different rate than it declares. Alerts and dashboards that rely on the rate (stale detection, panel intervals, database intervals) then misjudge the metric.",
			Action:  "If the data is right, correct rate or interval in the source's configuration. If the declared rate is right, find out why values are missing or sent too often (source load, network, a second producer).",
		}
		if measured > declared {
			e.Meaning += " More values arrive than declared: check for a second producer of the same metric."
		}
		return e
	case "infinite":
		return issueExplanation{
			Title:   "Infinite or NaN values",
			Finding: "The stored data contains infinite or NaN minimum or maximum values.",
			Meaning: "Typically a division by zero or a failed sensor read at the source. Aggregations and dashboards of this metric show wrong ranges.",
			Action:  "Fix the producer so it sends no such values; stored values stay until they expire.",
		}
	case "not_answering":
		return issueExplanation{
			Title:   "Client not answering",
			Finding: "Answered discovery earlier (last seen " + timeText(doc["last_seen_by_discovery"]) + "), but not in the last round (" + timeText(doc["discovery"]) + ").",
			Meaning: "The client has a configuration and was running, but is now stopped, crashed or cut off from RabbitMQ.",
			Action:  "Start it or look at its log. Refresh discovery first to rule out a timing problem.",
		}
	case "never_discovered":
		return issueExplanation{
			Title:   "Client never seen",
			Finding: "A configuration exists, but the client never answered discovery.",
			Meaning: "The client is not deployed, uses a different token, or never connected.",
			Action:  "Deploy it, or delete the configuration if it is obsolete.",
		}
	case "reconfigure_failed":
		e := issueExplanation{
			Title:   "Reconfigure failed",
			Finding: "The last reconfigure did not succeed.",
			Meaning: "The client did not accept its new configuration, so it may still run the old one.",
			Action:  "Read the error, fix the configuration and reconfigure again (the change can be rolled back from Changes).",
		}
		if has("error") {
			e.Finding = "Error: " + fmt.Sprint(doc["error"])
		}
		return e
	case "backlog":
		return issueExplanation{
			Title:   "Messages are piling up",
			Finding: fmt.Sprintf("%v messages wait in %s (threshold %v).", doc["messages_ready"], listText(doc["queues"]), doc["threshold"]),
			Meaning: "The client consumes slower than data arrives, or is stopped. Memory use of the broker grows and data is delayed.",
			Action:  "Check that the client runs and keeps up; for databases look at disk and ingest rate.",
		}
	case "state_unreachable":
		return issueExplanation{
			Title:   "Combinator state unavailable",
			Finding: "Error: " + fmt.Sprint(doc["error"]),
			Meaning: "The wizard cannot read the worker state of the combinator, so combinator checks are skipped.",
			Action:  "Check WIZARD_COMBINATOR_STATE and that the combinator's observation port is reachable.",
		}
	case "combinator_no_worker":
		return issueExplanation{
			Title:   "No combinator worker",
			Finding: "Configured in " + fmt.Sprint(doc["source"]) + ", but the combinator runs no worker for it.",
			Meaning: "The combinator has not loaded this metric, so it is never computed.",
			Action:  "Reconfigure the combinator; if that does not help, check its log for the configuration error.",
		}
	case "combinator_error":
		return issueExplanation{
			Title:   "Combinator worker error",
			Finding: "Error: " + fmt.Sprint(doc["error"]),
			Meaning: "The worker failed while computing this metric.",
			Action:  "Check the expression and its inputs (Trace dependencies).",
		}
	case "combinator_backlog":
		e := issueExplanation{
			Title:   "Combinator is falling behind",
			Finding: fmt.Sprintf("%v events are pending.", doc["pending_events"]),
			Meaning: "The worker cannot keep up or waits for an input that delivers no data.",
			Action:  "Look for a silent input with Trace dependencies.",
		}
		if has("waiting_for") {
			e.Finding += " Waiting for: " + listText(doc["waiting_for"]) + "."
		}
		return e
	}
	return issueExplanation{Title: strings.ReplaceAll(kind, "_", " "), Finding: issueDetails(doc)}
}

func numberOr(v any, fallback float64) float64 {
	if f, ok := numberValue(v); ok {
		return f
	}
	return fallback
}
