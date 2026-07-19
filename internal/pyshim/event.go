package pyshim

// SchemaVersion is the NDJSON envelope version this decoder understands.
// Every event line must carry a matching "v" field; anything else is
// treated as malformed (unsupported schema).
const SchemaVersion = 1

// EventType identifies the kind of NDJSON event emitted by the shim.
type EventType string

// Event types emitted by the shim, per the versioned NDJSON protocol.
const (
	EventRunStart      EventType = "run_start"
	EventSuiteBuilt    EventType = "suite_built"
	EventTestStart     EventType = "test_start"
	EventStdout        EventType = "stdout"
	EventStderr        EventType = "stderr"
	EventSubtestEnd    EventType = "subtest_end"
	EventTestEnd       EventType = "test_end"
	EventRunEnd        EventType = "run_end"
	EventCollectItem   EventType = "collect_item"
	EventCollectError  EventType = "collect_error"
	EventCollectFinish EventType = "collect_finish"
)

// Outcome enumerates the possible outcomes of a test or subtest.
type Outcome string

// Outcome values, in ascending order of aggregation precedence (see
// HighestPrecedenceOutcome): pass is lowest, error is highest.
const (
	OutcomePass              Outcome = "pass"
	OutcomeExpectedFailure   Outcome = "expected_failure"
	OutcomeSkip              Outcome = "skip"
	OutcomeUnexpectedSuccess Outcome = "unexpected_success"
	OutcomeFail              Outcome = "fail"
	OutcomeError             Outcome = "error"
)

// Event is the decoded representation of a single NDJSON line: the
// versioned envelope plus every event-specific field. Only the fields
// relevant to the concrete Event field are populated for a given event.
type Event struct {
	V     int       `json:"v"`
	Event EventType `json:"event"`
	TS    int64     `json:"ts"`
	RunID string    `json:"run_id"`

	// suite_built
	Total int `json:"total,omitempty"`

	// test_start / stdout / stderr / test_end / collect_item
	ID string `json:"id,omitempty"`

	// stdout / stderr (chunked, capped at 32KB per event)
	Data string `json:"data,omitempty"`

	// subtest_end
	ParentID  string `json:"parent_id,omitempty"`
	SubtestID string `json:"subtest_id,omitempty"`

	// collect_item: "method" or "function" (see py/pytestplugin/plugin.py's
	// _item_kind) -- the leaf's own kind; internal/discovery/
	// pytest_collect.go derives every ancestor Module/Class kind from the
	// "::"-separated nodeid itself, so the wire only needs to disambiguate
	// the terminal segment.
	Kind string `json:"kind,omitempty"`

	// collect_error: the id of the collection failure's synthesized/
	// deduped node -- named "nodeid" on the wire (not "id") to mirror
	// pytest_collectreport's own report.nodeid terminology.
	NodeID string `json:"nodeid,omitempty"`

	// test_end / subtest_end
	Outcome    Outcome `json:"outcome,omitempty"`
	DurationMs int64   `json:"duration_ms,omitempty"`
	Traceback  string  `json:"traceback,omitempty"`
	Assertion  string  `json:"assertion,omitempty"`

	// run_end
	Passed              int `json:"passed,omitempty"`
	Failed              int `json:"failed,omitempty"`
	Errored             int `json:"errored,omitempty"`
	Skipped             int `json:"skipped,omitempty"`
	ExpectedFailures    int `json:"expected_failures,omitempty"`
	UnexpectedSuccesses int `json:"unexpected_successes,omitempty"`
}
