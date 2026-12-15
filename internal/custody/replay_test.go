package custody

import (
	"strings"
	"testing"
	"time"
)

var testEpoch = time.Date(2026, time.December, 15, 6, 0, 0, 0, time.UTC)

func at(minutes int) time.Time { return testEpoch.Add(time.Duration(minutes) * time.Minute) }

// scanned builds an accepted scan for the replay tests. The log's own Append
// fills in sequence numbers and hashes; these go straight into Replay, which
// only reads the fields below.
func accepted(station Station, minutes int, operator string) ScanEvent {
	return ScanEvent{At: at(minutes), Station: station, Operator: operator, Accepted: true}
}

func refused(station Station, minutes int, code string) ScanEvent {
	return ScanEvent{At: at(minutes), Station: station, Accepted: false,
		Refusal: NewRefusal(code, "", "refused in a test")}
}

func rejected(minutes int, reason string) ScanEvent {
	return ScanEvent{At: at(minutes), Station: StationReject, Accepted: true, Reason: reason}
}

var serumRoute = []Station{StationReceipt, StationCentrifuge, StationAnalyser, StationReport}
var wholeRoute = []Station{StationReceipt, StationAnalyser, StationReport}

func TestReplayDerivesStateFromScansAlone(t *testing.T) {
	cases := []struct {
		name          string
		route         []Station
		events        []ScanEvent
		wantDone      []Station
		wantNext      Station
		wantComplete  bool
		wantRejected  bool
		wantRefusals  int
		wantScans     int
		wantRejReason string
	}{
		{
			name:     "nothing scanned yet waits at receipt",
			route:    serumRoute,
			wantNext: StationReceipt,
		},
		{
			name:     "received, waiting for the centrifuge",
			route:    serumRoute,
			events:   []ScanEvent{accepted(StationReceipt, 0, "Asha")},
			wantDone: []Station{StationReceipt}, wantNext: StationCentrifuge, wantScans: 1,
		},
		{
			name:  "whole blood skips the centrifuge",
			route: wholeRoute,
			events: []ScanEvent{
				accepted(StationReceipt, 0, "Asha"),
			},
			wantDone: []Station{StationReceipt}, wantNext: StationAnalyser, wantScans: 1,
		},
		{
			name:  "all four stations done",
			route: serumRoute,
			events: []ScanEvent{
				accepted(StationReceipt, 0, "Asha"),
				accepted(StationCentrifuge, 10, "Asha"),
				accepted(StationAnalyser, 25, "Ravi"),
				accepted(StationReport, 70, "Ravi"),
			},
			wantDone:     []Station{StationReceipt, StationCentrifuge, StationAnalyser, StationReport},
			wantNext:     "",
			wantComplete: true, wantScans: 4,
		},
		{
			name:  "refused scans are counted and change nothing else",
			route: serumRoute,
			events: []ScanEvent{
				accepted(StationReceipt, 0, "Asha"),
				refused(StationAnalyser, 5, RefusedOutOfOrder),
				refused(StationAnalyser, 6, RefusedOutOfOrder),
			},
			wantDone: []Station{StationReceipt}, wantNext: StationCentrifuge,
			wantRefusals: 2, wantScans: 3,
		},
		{
			name:  "a rejected sample has no next station and is not complete",
			route: serumRoute,
			events: []ScanEvent{
				accepted(StationReceipt, 0, "Asha"),
				rejected(3, "haemolysed"),
			},
			wantDone: []Station{StationReceipt}, wantNext: "", wantRejected: true,
			wantScans: 2, wantRejReason: "haemolysed",
		},
		{
			name:  "a duplicate in the file is not counted twice",
			route: wholeRoute,
			events: []ScanEvent{
				accepted(StationReceipt, 0, "Asha"),
				accepted(StationReceipt, 1, "Asha"),
			},
			wantDone: []Station{StationReceipt}, wantNext: StationAnalyser, wantScans: 2,
		},
		{
			name:         "a tube with no route is never complete and waits for nothing",
			route:        []Station{},
			events:       []ScanEvent{accepted(StationReceipt, 0, "Asha")},
			wantDone:     []Station{StationReceipt},
			wantNext:     "",
			wantComplete: false, wantScans: 1,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Replay("SVL-26-000137-H", c.route, c.events)
			if got.Next != c.wantNext {
				t.Errorf("next = %q, want %q", got.Next, c.wantNext)
			}
			if got.Complete != c.wantComplete {
				t.Errorf("complete = %v, want %v", got.Complete, c.wantComplete)
			}
			if got.Rejected != c.wantRejected {
				t.Errorf("rejected = %v, want %v", got.Rejected, c.wantRejected)
			}
			if got.RejectReason != c.wantRejReason {
				t.Errorf("reject reason = %q, want %q", got.RejectReason, c.wantRejReason)
			}
			if got.Refusals != c.wantRefusals {
				t.Errorf("refusals = %d, want %d", got.Refusals, c.wantRefusals)
			}
			if got.Scans != c.wantScans {
				t.Errorf("scans = %d, want %d", got.Scans, c.wantScans)
			}
			if len(got.Done) != len(c.wantDone) {
				t.Fatalf("done = %v, want %v", stationsOf(got.Done), c.wantDone)
			}
			for i, station := range c.wantDone {
				if got.Done[i].Station != station {
					t.Errorf("done[%d] = %q, want %q", i, got.Done[i].Station, station)
				}
			}
		})
	}
}

func stationsOf(done []StationStamp) []Station {
	out := make([]Station, 0, len(done))
	for _, d := range done {
		out = append(out, d.Station)
	}
	return out
}

// TestEvaluateScanCoversTheWaysASampleGetsMixedUp is the table this whole tool
// is for. Each row is a real way a tube ends up with the wrong result against
// it in a small laboratory.
func TestEvaluateScanCoversTheWaysASampleGetsMixedUp(t *testing.T) {
	cases := []struct {
		name     string
		route    []Station
		events   []ScanEvent
		station  Station
		wantCode string // empty means the scan should be accepted
		wantSays string // a phrase the refusal must contain, so the message stays useful
	}{
		{
			name:    "the ordinary case: receipt first",
			route:   serumRoute,
			station: StationReceipt,
		},
		{
			name:     "a second scan at the same station",
			route:    serumRoute,
			events:   []ScanEvent{accepted(StationReceipt, 0, "Asha")},
			station:  StationReceipt,
			wantCode: RefusedDuplicateStation,
			wantSays: "already scanned",
		},
		{
			name:     "the analyser before the centrifuge",
			route:    serumRoute,
			events:   []ScanEvent{accepted(StationReceipt, 0, "Asha")},
			station:  StationAnalyser,
			wantCode: RefusedOutOfOrder,
			wantSays: "Centrifuge",
		},
		{
			name:     "the analyser before anything at all",
			route:    serumRoute,
			station:  StationAnalyser,
			wantCode: RefusedOutOfOrder,
			wantSays: "Receipt",
		},
		{
			name:     "reporting before the analyser",
			route:    wholeRoute,
			events:   []ScanEvent{accepted(StationReceipt, 0, "Asha")},
			station:  StationReport,
			wantCode: RefusedOutOfOrder,
			wantSays: "Analyser",
		},
		{
			name:  "anything at all after the sample was rejected",
			route: serumRoute,
			events: []ScanEvent{
				accepted(StationReceipt, 0, "Asha"),
				rejected(3, "clotted"),
			},
			station:  StationCentrifuge,
			wantCode: RefusedRejectedSample,
			wantSays: "goes no further",
		},
		{
			name: "receipt again after the sample was rejected",
			events: []ScanEvent{
				accepted(StationReceipt, 0, "Asha"),
				rejected(3, "clotted"),
			},
			route:    serumRoute,
			station:  StationReceipt,
			wantCode: RefusedRejectedSample,
		},
		{
			name: "rejecting an already rejected sample",
			events: []ScanEvent{
				accepted(StationReceipt, 0, "Asha"),
				rejected(3, "clotted"),
			},
			route:    serumRoute,
			station:  StationReject,
			wantCode: RefusedRejectedSample,
		},
		{
			name:     "the centrifuge for a tube that is never spun",
			route:    wholeRoute,
			events:   []ScanEvent{accepted(StationReceipt, 0, "Asha")},
			station:  StationCentrifuge,
			wantCode: RefusedNotOnRoute,
			wantSays: "does not go through",
		},
		{
			name:    "rejecting a sample part way along is always allowed",
			route:   serumRoute,
			events:  []ScanEvent{accepted(StationReceipt, 0, "Asha"), accepted(StationCentrifuge, 9, "Asha")},
			station: StationReject,
		},
		{
			name:  "rejecting a sample after it has been reported",
			route: wholeRoute,
			events: []ScanEvent{
				accepted(StationReceipt, 0, "Asha"),
				accepted(StationAnalyser, 20, "Ravi"),
				accepted(StationReport, 60, "Ravi"),
			},
			station:  StationReject,
			wantCode: RefusedCompleted,
			wantSays: "report amendment",
		},
		{
			name:  "a second reporting scan on a finished tube",
			route: wholeRoute,
			events: []ScanEvent{
				accepted(StationReceipt, 0, "Asha"),
				accepted(StationAnalyser, 20, "Ravi"),
				accepted(StationReport, 60, "Ravi"),
			},
			station:  StationReport,
			wantCode: RefusedDuplicateStation,
		},
		{
			name:  "a refused earlier scan does not count as that station being done",
			route: serumRoute,
			events: []ScanEvent{
				accepted(StationReceipt, 0, "Asha"),
				refused(StationCentrifuge, 4, RefusedInvalid),
			},
			station:  StationAnalyser,
			wantCode: RefusedOutOfOrder,
			wantSays: "Centrifuge",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			state := Replay("SVL-26-000137-H", c.route, c.events)
			err := EvaluateScan(state, c.station)
			if c.wantCode == "" {
				if err != nil {
					t.Fatalf("the scan should have been accepted, but was refused: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("the scan should have been refused with %q, but was accepted", c.wantCode)
			}
			refusal, ok := AsRefusal(err)
			if !ok {
				t.Fatalf("got a plain error, not a refusal: %v", err)
			}
			if refusal.Code != c.wantCode {
				t.Errorf("refused with %q, want %q (%s)", refusal.Code, c.wantCode, refusal.Reason)
			}
			if c.wantSays != "" && !strings.Contains(refusal.Reason, c.wantSays) {
				t.Errorf("the refusal should mention %q; it says %q", c.wantSays, refusal.Reason)
			}
			if refusal.Reason == "" {
				t.Error("a refusal with no reason")
			}
		})
	}
}

func TestEvaluateScanWalksAWholeRouteInOrder(t *testing.T) {
	events := []ScanEvent{}
	for i, station := range serumRoute {
		state := Replay("SVL-26-000137-H", serumRoute, events)
		if err := EvaluateScan(state, station); err != nil {
			t.Fatalf("step %d (%s) was refused: %v", i+1, station, err)
		}
		// Every station later on the route must still be out of order.
		for _, later := range serumRoute[i+1:] {
			if later == station {
				continue
			}
			if err := EvaluateScan(state, later); err == nil {
				t.Errorf("at step %d, a scan at %s should still be out of order", i+1, later)
			}
		}
		events = append(events, accepted(station, i*10, "Asha"))
	}
	final := Replay("SVL-26-000137-H", serumRoute, events)
	if !final.Complete {
		t.Fatal("after all four stations the tube should be complete")
	}
	if final.Next != "" {
		t.Errorf("a complete tube waits for nothing, not %q", final.Next)
	}
}
