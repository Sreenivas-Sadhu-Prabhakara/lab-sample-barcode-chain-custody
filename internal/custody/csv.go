package custody

import (
	"encoding/csv"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// Two exports, deliberately separate.
//
// The custody log carries no name and no age: an accession number, a station,
// a time, an operator and an outcome. That is the whole of it, and it means a
// laboratory can hand its custody trail to an assessor, a referring clinician
// or an insurer without handing over who the samples came from. The tube
// register, which does carry names, is the one that stays inside.

// WriteLogCSV writes the custody log. No patient details appear in it.
func WriteLogCSV(w io.Writer, log *Log) error {
	out := csv.NewWriter(w)
	if err := out.Write([]string{
		"seq", "at_utc", "accession", "scanned", "station", "operator",
		"accepted", "refusal_code", "refusal_reason", "reject_reason", "note", "entry_hash",
	}); err != nil {
		return err
	}
	for _, e := range log.Events {
		code, reason := "", ""
		if e.Refusal != nil {
			code, reason = e.Refusal.Code, e.Refusal.Reason
		}
		if err := out.Write([]string{
			strconv.Itoa(e.Seq),
			e.At.UTC().Format(time.RFC3339),
			e.Accession,
			e.Scanned,
			string(e.Station),
			e.Operator,
			strconv.FormatBool(e.Accepted),
			code,
			reason,
			e.Reason,
			e.Note,
			e.Hash,
		}); err != nil {
			return err
		}
	}
	out.Flush()
	return out.Error()
}

// WriteTubeCSV writes the tube register with the patient linkage. This one has
// names in it.
func WriteTubeCSV(w io.Writer, r *Register, asOf time.Time) error {
	out := csv.NewWriter(w)
	if err := out.Write([]string{
		"accession", "patient_id", "patient_name", "age_years", "sex",
		"tube_type", "tests", "collected_at_utc", "collected_by", "registered_at_utc",
		"route", "stations_done", "next_station", "status", "refusals",
	}); err != nil {
		return err
	}
	for _, row := range r.Board(asOf) {
		done := make([]string, 0, len(row.State.Done))
		for _, d := range row.State.Done {
			done = append(done, string(d.Station))
		}
		route := make([]string, 0, len(row.Tube.Route))
		for _, s := range row.Tube.Route {
			route = append(route, string(s))
		}
		age, sex := "", ""
		if patient, err := r.PatientOf(row.Tube); err == nil {
			if patient.AgeYears > 0 {
				age = strconv.Itoa(patient.AgeYears)
			}
			sex = patient.Sex
		}
		if err := out.Write([]string{
			row.Tube.Accession,
			row.Tube.PatientID,
			row.Patient,
			age,
			sex,
			row.Tube.TubeType,
			strings.Join(row.Tube.Tests, "; "),
			formatTime(row.Tube.CollectedAt),
			row.Tube.CollectedBy,
			formatTime(row.Tube.RegisteredAt),
			strings.Join(route, ">"),
			strings.Join(done, ">"),
			string(row.State.Next),
			row.Status,
			strconv.Itoa(row.State.Refusals),
		}); err != nil {
			return err
		}
	}
	out.Flush()
	return out.Error()
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// ChainStatus is what the interface shows about the integrity of the log.
type ChainStatus struct {
	Entries int    `json:"entries"`
	Intact  bool   `json:"intact"`
	Problem string `json:"problem,omitempty"`
	// Head is the hash of the last entry. Write it down at the end of a day
	// and the whole log up to that point is pinned: any later change to any
	// earlier entry gives a different head.
	Head string `json:"head,omitempty"`
}

// Chain reports on the custody log's integrity.
func (r *Register) Chain() ChainStatus {
	out := ChainStatus{Entries: r.Log.Len(), Intact: true}
	if err := r.Log.Verify(); err != nil {
		out.Intact = false
		out.Problem = err.Error()
	}
	if last, ok := r.Log.Last(); ok {
		out.Head = last.Hash
	}
	return out
}

// RejectionSummary counts rejections by reason, which is the number a
// laboratory is asked for and almost never has: how often samples arrive
// unusable, and why.
type RejectionSummary struct {
	Reason string `json:"reason"`
	Label  string `json:"label"`
	Count  int    `json:"count"`
}

// Rejections summarises the rejected samples by reason.
func (r *Register) Rejections() []RejectionSummary {
	labels := map[string]string{}
	order := []string{}
	for _, reason := range r.RejectReasons {
		labels[reason.Code] = reason.Label
		order = append(order, reason.Code)
	}
	counts := map[string]int{}
	for _, tube := range r.Tubes {
		state := r.StateOf(tube)
		if state.Rejected {
			counts[state.RejectReason]++
		}
	}
	out := []RejectionSummary{}
	for _, code := range order {
		if counts[code] > 0 {
			out = append(out, RejectionSummary{Reason: code, Label: labels[code], Count: counts[code]})
		}
	}
	for code, count := range counts {
		if _, known := labels[code]; !known {
			out = append(out, RejectionSummary{Reason: code, Label: fmt.Sprintf("%s (no longer on the list)", code), Count: count})
		}
	}
	return out
}
