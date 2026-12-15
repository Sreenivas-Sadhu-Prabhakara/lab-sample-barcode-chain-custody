package custody

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// The custody log is the tool. Everything else — the barcodes, the tube types,
// the routes — exists to put correct entries into it.
//
// Three rules, and they are not negotiable:
//
//  1. It is append-only. There is no method on Log that changes an entry and
//     no method that removes one. Not "a method nobody calls" — there is no
//     such method to call.
//  2. It cannot be back-dated. An entry timestamped before the entry in front
//     of it is refused. The clock may stand still — two scans in the same
//     second are ordinary — but it may not run backwards.
//  3. Every state is derived by replaying it. There is no current-station
//     field on a tube anywhere in this package. Where the tube has got to is
//     computed from its scans, every time it is asked for, so the log and the
//     board can never disagree.
//
// The entries are also chained by hash, so an edit made outside this tool — in
// a text editor, on the data file — is detectable rather than merely
// discouraged. That is tamper evidence, not tamper proofing: anybody who can
// write the file can rewrite the whole chain. What it catches is the realistic
// case, which is somebody fixing up one awkward line.

// A ScanEvent is one scan. It is written once and never touched again.
//
// Refused scans are recorded too, and that is deliberate. "Somebody presented
// an unreadable label at the analyser at 10:42, and the tool refused it" is
// exactly the evidence that explains, three weeks later, why a sample was
// recollected. A log of only the scans that went well is a log of nothing.
type ScanEvent struct {
	// Seq is 1-based and strictly increasing, assigned by Append.
	Seq int `json:"seq"`
	// At is when the scan happened, in UTC. Not when the sample was
	// collected — that is on the tube, may legitimately be in the past, and
	// is a different fact.
	At time.Time `json:"at"`
	// Accession is the canonical accession number this scan resolved to, or
	// empty if it resolved to nothing.
	Accession string `json:"accession"`
	// Scanned is exactly what the scanner or the keyboard sent, before any
	// tidying. Kept because the difference between it and Accession is often
	// the whole story.
	Scanned  string  `json:"scanned"`
	Station  Station `json:"station"`
	Operator string  `json:"operator"`
	// Accepted says whether this scan moved the sample along. A refused scan
	// is in the log but changes no state.
	Accepted bool `json:"accepted"`
	// Refusal is why not, when Accepted is false. Never nil in that case.
	Refusal *Refusal `json:"refusal,omitempty"`
	// Reason is the rejection reason code, on an accepted scan at the reject
	// station and nowhere else.
	Reason string `json:"reason,omitempty"`
	Note   string `json:"note,omitempty"`
	// Prev is the Hash of the entry before this one, empty for the first.
	Prev string `json:"prev"`
	// Hash is this entry's own hash, over its contents and Prev.
	Hash string `json:"hash"`
}

// canonical is the exact byte string an entry is hashed over. Every field is
// quoted, so no value can impersonate a field boundary; Hash itself is not
// included, because it is the output.
func (e ScanEvent) canonical() string {
	refusalCode, refusalReason, refusalDetail := "", "", ""
	if e.Refusal != nil {
		refusalCode, refusalReason, refusalDetail = e.Refusal.Code, e.Refusal.Reason, e.Refusal.Detail
	}
	fields := []string{
		strconv.Itoa(e.Seq),
		e.At.UTC().Format(time.RFC3339Nano),
		e.Accession,
		e.Scanned,
		string(e.Station),
		e.Operator,
		strconv.FormatBool(e.Accepted),
		refusalCode,
		refusalReason,
		refusalDetail,
		e.Reason,
		e.Note,
		e.Prev,
	}
	quoted := make([]string, 0, len(fields))
	for _, f := range fields {
		quoted = append(quoted, strconv.Quote(f))
	}
	return strings.Join(quoted, "|")
}

// hashOf is the entry's hash: SHA-256 over its canonical form, hex.
func (e ScanEvent) hashOf() string {
	sum := sha256.Sum256([]byte(e.canonical()))
	return hex.EncodeToString(sum[:])
}

// A Log is the append-only sequence of scans.
//
// Events is exported because it is marshalled to the data file and read by the
// interface. Nothing in this package writes to an element of it after Append
// has returned, and nothing removes one.
type Log struct {
	Events []ScanEvent `json:"events"`
}

// Len is how many scans have been recorded, accepted and refused together.
func (l *Log) Len() int { return len(l.Events) }

// Last is the most recent entry.
func (l *Log) Last() (ScanEvent, bool) {
	if len(l.Events) == 0 {
		return ScanEvent{}, false
	}
	return l.Events[len(l.Events)-1], true
}

// Append writes one scan to the end of the log and returns it as written, with
// its sequence number, its link to the entry before it and its hash filled in.
//
// It refuses a back-dated entry. It refuses an entry with no station. It
// refuses a refused entry that carries no reason, because an entry that says
// "refused" and not why is worse than no entry. Nothing is appended when it
// refuses.
func (l *Log) Append(e ScanEvent) (ScanEvent, error) {
	if e.Station == "" {
		return ScanEvent{}, refuse(RefusedInvalid, e.Scanned, "a scan has to be at a station")
	}
	if !e.Accepted && e.Refusal == nil {
		return ScanEvent{}, refuse(RefusedInvalid, e.Scanned, "a refused scan has to say why it was refused")
	}
	if e.At.IsZero() {
		return ScanEvent{}, refuse(RefusedInvalid, e.Scanned, "a scan has to carry the time it happened")
	}
	e.At = e.At.UTC().Truncate(time.Second)

	prev, hasPrev := l.Last()
	if hasPrev {
		if e.At.Before(prev.At) {
			return ScanEvent{}, refuse(RefusedBackDated, e.At.Format(time.RFC3339),
				"this scan is timestamped %s, which is before the last entry in the log at %s. The custody log is not back-dated: check this machine's clock",
				e.At.Format(time.RFC3339), prev.At.Format(time.RFC3339))
		}
		e.Seq = prev.Seq + 1
		e.Prev = prev.Hash
	} else {
		e.Seq = 1
		e.Prev = ""
	}
	e.Hash = e.hashOf()
	l.Events = append(l.Events, e)
	return e, nil
}

// Verify walks the whole chain and reports the first entry that does not
// agree with it: a sequence number out of step, a timestamp that went
// backwards, a broken link, or an entry whose contents no longer match its own
// hash.
//
// This is what makes "no edits" checkable instead of merely stated. Run it
// after loading the data file — the tool does — and before trusting an
// exported log.
func (l *Log) Verify() error {
	var prev ScanEvent
	for i, e := range l.Events {
		if e.Seq != i+1 {
			return fmt.Errorf("entry %d of the custody log is numbered %d: entries have been removed, reordered or inserted", i+1, e.Seq)
		}
		if i == 0 {
			if e.Prev != "" {
				return fmt.Errorf("the first entry of the custody log links to an entry before it, so the start of the log is missing")
			}
		} else {
			if e.Prev != prev.Hash {
				return fmt.Errorf("entry %d of the custody log does not link to entry %d: the chain is broken, so an entry has been changed or removed", e.Seq, prev.Seq)
			}
			if e.At.Before(prev.At) {
				return fmt.Errorf("entry %d of the custody log is timestamped before entry %d, which this tool never writes", e.Seq, prev.Seq)
			}
		}
		if got := e.hashOf(); got != e.Hash {
			return fmt.Errorf("entry %d of the custody log has been edited: its contents hash to %s but it carries %s", e.Seq, short(got), short(e.Hash))
		}
		prev = e
	}
	return nil
}

func short(hash string) string {
	if len(hash) <= 12 {
		return hash
	}
	return hash[:12] + "…"
}

// For is every scan recorded against one accession number, in the order they
// happened.
func (l *Log) For(accession string) []ScanEvent {
	out := []ScanEvent{}
	for _, e := range l.Events {
		if e.Accession == accession {
			out = append(out, e)
		}
	}
	return out
}

// Recent is the last n entries, newest first, for the board.
func (l *Log) Recent(n int) []ScanEvent {
	out := []ScanEvent{}
	if n <= 0 {
		return out
	}
	for i := len(l.Events) - 1; i >= 0 && len(out) < n; i-- {
		out = append(out, l.Events[i])
	}
	return out
}

// Unresolved is every refused scan that never resolved to a tube at all —
// somebody scanned something and the tool could not say what it was. These are
// the ones worth a human look at the end of a shift, because each one is a
// sample that was in somebody's hand and did not get where it was going.
func (l *Log) Unresolved() []ScanEvent {
	out := []ScanEvent{}
	for _, e := range l.Events {
		if !e.Accepted && e.Accession == "" {
			out = append(out, e)
		}
	}
	return out
}
