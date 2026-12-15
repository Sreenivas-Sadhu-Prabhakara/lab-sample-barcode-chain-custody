package custody

import (
	"time"
)

// Where a tube has got to is never stored. It is replayed from its scans,
// every time anybody asks, by the two functions in this file: Replay builds
// the state, EvaluateScan decides whether the next scan belongs.
//
// This is the whole reason the tool can be trusted. A current-station field
// would be one more thing that can be wrong, and the one thing nobody would
// think to check — a tube whose field says "analyser" and whose log says it
// never left receipt is a tube that will be reported. Here that state cannot
// be represented.

// A StationStamp is one accepted scan, reduced to what the board needs.
type StationStamp struct {
	Station  Station   `json:"station"`
	Label    string    `json:"label"`
	At       time.Time `json:"at"`
	Operator string    `json:"operator"`
	Seq      int       `json:"seq"`
}

// A TubeState is where a tube has got to, derived from nothing but its scans.
type TubeState struct {
	Accession string    `json:"accession"`
	Route     []Station `json:"route"`
	// Done is the accepted route scans, in the order they were accepted.
	Done []StationStamp `json:"done"`
	// Next is the station this tube is waiting for, empty when it is
	// finished or rejected.
	Next      Station `json:"next"`
	NextLabel string  `json:"nextLabel"`
	// Complete is every station on the route scanned.
	Complete bool `json:"complete"`
	// Rejected takes the sample out of play for good.
	Rejected     bool      `json:"rejected"`
	RejectedAt   time.Time `json:"rejectedAt,omitempty"`
	RejectReason string    `json:"rejectReason,omitempty"`
	RejectNote   string    `json:"rejectNote,omitempty"`
	// Scans and Refusals count every entry in the log against this tube,
	// because a tube that was refused four times before it was accepted is a
	// tube somebody had trouble with.
	Scans    int       `json:"scans"`
	Refusals int       `json:"refusals"`
	LastAt   time.Time `json:"lastAt,omitempty"`
	// LastRefusal is the most recent refusal against this tube, so the board
	// can show what went wrong without opening the log.
	LastRefusal *Refusal `json:"lastRefusal,omitempty"`
}

// Replay derives a tube's state from its route and its scans.
//
// Only accepted scans move it along; refused ones are counted and the last one
// is kept, and change nothing else. Events must be the scans for this tube, in
// log order.
func Replay(accession string, route []Station, events []ScanEvent) TubeState {
	state := TubeState{
		Accession: accession,
		Route:     append([]Station{}, route...),
		Done:      []StationStamp{},
	}
	done := make(map[Station]bool, len(route))

	for _, e := range events {
		state.Scans++
		state.LastAt = e.At
		if !e.Accepted {
			state.Refusals++
			state.LastRefusal = e.Refusal
			continue
		}
		if e.Station == StationReject {
			state.Rejected = true
			state.RejectedAt = e.At
			state.RejectReason = e.Reason
			state.RejectNote = e.Note
			continue
		}
		if done[e.Station] {
			// Append never writes this — an accepted duplicate is refused
			// before it reaches the log — but replaying a file somebody has
			// edited must not double-count it.
			continue
		}
		done[e.Station] = true
		state.Done = append(state.Done, StationStamp{
			Station: e.Station, Label: e.Station.Label(), At: e.At, Operator: e.Operator, Seq: e.Seq,
		})
	}

	state.Complete = len(route) > 0
	for _, station := range route {
		if !done[station] {
			state.Complete = false
			if state.Next == "" {
				state.Next = station
				state.NextLabel = station.Label()
			}
		}
	}
	if state.Rejected {
		state.Next, state.NextLabel, state.Complete = "", "", false
	}
	return state
}

// EvaluateScan decides whether a scan of this tube at this station belongs,
// and refuses it by name when it does not.
//
// It is pure: a state, a station, an answer. Every mix-up a barcode is
// supposed to prevent comes through here, which is why it is the most heavily
// tested function in the tool.
func EvaluateScan(state TubeState, station Station) error {
	if state.Rejected {
		when := state.RejectedAt.Format(time.RFC3339)
		return refuse(RefusedRejectedSample, state.Accession,
			"%s was rejected on %s and goes no further. If this is a fresh sample it needs a fresh accession number and a fresh label — do not reuse this one",
			state.Accession, when)
	}

	if station == StationReject {
		if state.Complete {
			return refuse(RefusedCompleted, state.Accession,
				"%s has finished its route and reporting has it. Rejecting the sample now would not unsay the result; take this up as a report amendment instead",
				state.Accession)
		}
		return nil
	}

	position, onRoute := routePosition(state.Route, station)
	if !onRoute {
		return refuse(RefusedNotOnRoute, state.Accession,
			"%s does not go through %s. Its route is %s — check you have the right tube, or the right bench",
			state.Accession, station.Label(), RouteText(state.Route))
	}

	doneAt := map[Station]StationStamp{}
	for _, d := range state.Done {
		doneAt[d.Station] = d
	}
	if already, ok := doneAt[station]; ok {
		return refuse(RefusedDuplicateStation, state.Accession,
			"%s was already scanned at %s on %s by %s. Scanning it twice records a journey it did not make",
			state.Accession, station.Label(), already.At.Format(time.RFC3339), operatorOrUnnamed(already.Operator))
	}
	for i := 0; i < position; i++ {
		if _, ok := doneAt[state.Route[i]]; !ok {
			return refuse(RefusedOutOfOrder, state.Accession,
				"%s has not been scanned at %s yet, and that comes before %s on its route (%s). Either the earlier scan was missed or this is not the tube you think it is",
				state.Accession, state.Route[i].Label(), station.Label(), RouteText(state.Route))
		}
	}
	return nil
}

func routePosition(route []Station, station Station) (int, bool) {
	for i, s := range route {
		if s == station {
			return i, true
		}
	}
	return 0, false
}

func operatorOrUnnamed(operator string) string {
	if operator == "" {
		return "somebody who did not give a name"
	}
	return operator
}
