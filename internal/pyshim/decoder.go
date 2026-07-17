package pyshim

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// MalformedLineThreshold is the number of malformed lines observed within
// a single run after which the NDJSON stream can no longer be trusted as
// authoritative (see design: "Stream-corruption threshold mid-run").
// Crossing this threshold is a signal for the caller to trigger fallback
// mode; the Decoder itself only counts, it never triggers anything.
const MalformedLineThreshold = 5

// scannerInitialBufferSize and scannerMaxTokenSize size the underlying
// bufio.Scanner so a single line comfortably exceeds the 32KB per-event
// payload cap without risking bufio.ErrTooLong.
const (
	scannerInitialBufferSize = 64 * 1024
	scannerMaxTokenSize      = 1 << 20 // 1MB
)

// MalformedLine records one line that failed to decode as a valid Event,
// kept for debugging (bounded ring, most-recent entries only).
type MalformedLine struct {
	Line string
	Err  error
}

// Decoder reads NDJSON events from an io.Reader, one JSON object per line.
// A Decoder is keyed to a single spawned process (one run): its malformed
// line counter starts at zero at construction time and applies from the
// very first byte read, so corrupted lines arriving before a valid
// run_start is even parsed still count toward the current run's
// threshold. The counter is never reset for the life of the Decoder, and a
// previous run's Decoder (and its count) never contributes to a new one.
//
// Malformed lines are never returned as decode errors -- they are
// skipped-and-logged internally per design. Next only returns an error for
// genuine I/O failures, or io.EOF when the underlying reader is exhausted.
type Decoder struct {
	scanner        *bufio.Scanner
	malformedCount int
	malformedLines []MalformedLine
	maxRingSize    int
}

// NewDecoder creates a Decoder reading from r.
func NewDecoder(r io.Reader) *Decoder {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, scannerInitialBufferSize), scannerMaxTokenSize)
	return &Decoder{
		scanner:     scanner,
		maxRingSize: 32,
	}
}

// Next reads and decodes the next well-formed NDJSON line. It transparently
// skips (and counts) malformed lines, returning io.EOF once the underlying
// reader is exhausted with no further valid events.
func (d *Decoder) Next() (Event, error) {
	for d.scanner.Scan() {
		line := d.scanner.Text()
		if strings.TrimSpace(line) == "" {
			continue
		}

		var ev Event
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			d.recordMalformed(line, err)
			continue
		}
		if ev.V != SchemaVersion {
			d.recordMalformed(line, fmt.Errorf("unsupported schema version %d", ev.V))
			continue
		}
		if ev.Event == "" {
			d.recordMalformed(line, fmt.Errorf("missing event type"))
			continue
		}
		return ev, nil
	}
	if err := d.scanner.Err(); err != nil {
		return Event{}, err
	}
	return Event{}, io.EOF
}

func (d *Decoder) recordMalformed(line string, err error) {
	d.malformedCount++
	if len(d.malformedLines) < d.maxRingSize {
		d.malformedLines = append(d.malformedLines, MalformedLine{Line: line, Err: err})
	}
}

// MalformedCount returns the running total of malformed lines seen since
// this Decoder was created (i.e. since the process it reads from was
// spawned).
func (d *Decoder) MalformedCount() int { return d.malformedCount }

// MalformedThresholdCrossed reports whether MalformedCount has reached
// MalformedLineThreshold for the current run.
func (d *Decoder) MalformedThresholdCrossed() bool {
	return d.malformedCount >= MalformedLineThreshold
}

// MalformedLines returns a bounded, insertion-order snapshot of malformed
// lines observed so far (for debugging/diagnostics).
func (d *Decoder) MalformedLines() []MalformedLine {
	out := make([]MalformedLine, len(d.malformedLines))
	copy(out, d.malformedLines)
	return out
}
