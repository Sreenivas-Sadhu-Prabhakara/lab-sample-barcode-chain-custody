package custody

import (
	"strings"
	"testing"
	"time"
)

func TestAppendNumbersAndChainsEntries(t *testing.T) {
	log := &Log{}
	for i := 0; i < 5; i++ {
		written, err := log.Append(ScanEvent{
			At: at(i * 10), Station: StationReceipt, Accession: "SVL-26-000137-H",
			Operator: "Asha", Accepted: true,
		})
		if err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
		if written.Seq != i+1 {
			t.Errorf("entry %d numbered %d", i+1, written.Seq)
		}
		if written.Hash == "" {
			t.Error("an entry with no hash is an entry nobody can check")
		}
		if i == 0 && written.Prev != "" {
			t.Error("the first entry must not link to anything")
		}
		if i > 0 && written.Prev != log.Events[i-1].Hash {
			t.Errorf("entry %d does not link to entry %d", i+1, i)
		}
	}
	if err := log.Verify(); err != nil {
		t.Fatalf("a log this tool wrote must verify: %v", err)
	}
	if log.Len() != 5 {
		t.Errorf("len = %d, want 5", log.Len())
	}
}

func TestAppendRefusesABackDatedEntry(t *testing.T) {
	log := &Log{}
	if _, err := log.Append(ScanEvent{At: at(60), Station: StationReceipt, Accepted: true}); err != nil {
		t.Fatal(err)
	}
	_, err := log.Append(ScanEvent{At: at(59), Station: StationCentrifuge, Accepted: true})
	if err == nil {
		t.Fatal("a scan timestamped before the entry in front of it must be refused: back-dating a custody log is the thing the log exists to make impossible")
	}
	refusal, ok := AsRefusal(err)
	if !ok || refusal.Code != RefusedBackDated {
		t.Fatalf("want a back-dated refusal, got %v", err)
	}
	if log.Len() != 1 {
		t.Errorf("the refused entry must not be in the log; len = %d", log.Len())
	}

	// The same second is fine: two scans in one second is ordinary.
	if _, err := log.Append(ScanEvent{At: at(60), Station: StationCentrifuge, Accepted: true}); err != nil {
		t.Fatalf("two scans in the same second must be allowed: %v", err)
	}
}

func TestAppendRefusesEntriesItCouldNotExplain(t *testing.T) {
	cases := []struct {
		name  string
		event ScanEvent
	}{
		{"no station", ScanEvent{At: at(0), Accepted: true}},
		{"no timestamp", ScanEvent{Station: StationReceipt, Accepted: true}},
		{"refused with no reason", ScanEvent{At: at(0), Station: StationReceipt, Accepted: false}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			log := &Log{}
			if _, err := log.Append(c.event); err == nil {
				t.Fatal("this entry should have been refused")
			}
			if log.Len() != 0 {
				t.Error("nothing should have been written")
			}
		})
	}
}

func TestLogRecordsRefusalsAsWellAsAcceptances(t *testing.T) {
	log := &Log{}
	if _, err := log.Append(ScanEvent{
		At: at(0), Station: StationAnalyser, Scanned: "SVL-26-000999-Q", Accepted: false,
		Refusal: NewRefusal(RefusedUnknownTube, "SVL-26-000999-Q", "no tube with that number is registered"),
	}); err != nil {
		t.Fatalf("a refused scan must still be recordable: %v", err)
	}
	if log.Len() != 1 {
		t.Fatal("a refused scan belongs in the log — it is evidence that somebody had a sample in their hand that did not get where it was going")
	}
	unresolved := log.Unresolved()
	if len(unresolved) != 1 {
		t.Fatalf("unresolved = %d, want 1", len(unresolved))
	}
	if unresolved[0].Refusal == nil || unresolved[0].Refusal.Reason == "" {
		t.Error("a logged refusal with no reason explains nothing")
	}
}

func TestVerifyCatchesEveryWayAnEntryCanBeTamperedWith(t *testing.T) {
	build := func(t *testing.T) *Log {
		t.Helper()
		log := &Log{}
		for i, station := range serumRoute {
			if _, err := log.Append(ScanEvent{
				At: at(i * 10), Station: station, Accession: "SVL-26-000137-H",
				Operator: "Asha", Accepted: true,
			}); err != nil {
				t.Fatal(err)
			}
		}
		return log
	}

	cases := []struct {
		name   string
		break_ func(log *Log)
		says   string
	}{
		{
			name:   "an operator's name changed",
			break_: func(log *Log) { log.Events[1].Operator = "Somebody Else" },
			says:   "has been edited",
		},
		{
			name:   "a timestamp moved earlier",
			break_: func(log *Log) { log.Events[2].At = at(-100) },
			says:   "timestamped before entry",
		},
		{
			name:   "a station changed",
			break_: func(log *Log) { log.Events[2].Station = StationReport },
			says:   "has been edited",
		},
		{
			name:   "a refused scan turned into an accepted one",
			break_: func(log *Log) { log.Events[3].Accepted = false },
			says:   "has been edited",
		},
		{
			name:   "an entry deleted from the middle",
			break_: func(log *Log) { log.Events = append(log.Events[:1], log.Events[2:]...) },
			says:   "numbered",
		},
		{
			name:   "the last entry deleted",
			break_: func(log *Log) { log.Events = log.Events[:3] },
			says:   "", // renumbering stays consistent, so this one is caught by the head hash, not by Verify
		},
		{
			name: "an entry inserted with a plausible hash of its own",
			break_: func(log *Log) {
				fake := ScanEvent{Seq: 3, At: at(15), Station: StationAnalyser,
					Accession: "SVL-26-000137-H", Operator: "Asha", Accepted: true, Prev: log.Events[1].Hash}
				fake.Hash = fake.hashOf()
				rest := append([]ScanEvent{}, log.Events[2:]...)
				log.Events = append(append(log.Events[:2], fake), rest...)
			},
			says: "numbered",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			log := build(t)
			head := log.Events[len(log.Events)-1].Hash
			c.break_(log)
			err := log.Verify()
			if c.says == "" {
				// Truncation at the end leaves a consistent chain: the
				// remaining entries really were written, in that order. What
				// detects it is the head hash somebody wrote down, which is
				// why Chain reports one.
				if err != nil {
					t.Fatalf("a truncated log is internally consistent; Verify should pass. Got %v", err)
				}
				if log.Events[len(log.Events)-1].Hash == head {
					t.Fatal("the head hash must change when the end of the log is removed, or there is nothing to notice")
				}
				return
			}
			if err == nil {
				t.Fatalf("Verify did not notice: %s", c.name)
			}
			if !strings.Contains(err.Error(), c.says) {
				t.Errorf("the complaint should contain %q; it says %q", c.says, err.Error())
			}
		})
	}
}

func TestVerifyPassesAnEmptyLog(t *testing.T) {
	log := &Log{}
	if err := log.Verify(); err != nil {
		t.Fatalf("an empty log is intact: %v", err)
	}
	if _, ok := log.Last(); ok {
		t.Error("an empty log has no last entry")
	}
}

func TestForAndRecent(t *testing.T) {
	log := &Log{}
	for i := 0; i < 6; i++ {
		accession := "SVL-26-000137-H"
		if i%2 == 1 {
			accession = "SVL-26-000138-W"
		}
		if _, err := log.Append(ScanEvent{
			At: at(i), Station: StationReceipt, Accession: accession, Accepted: true,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if got := len(log.For("SVL-26-000137-H")); got != 3 {
		t.Errorf("For = %d entries, want 3", got)
	}
	if got := log.For("SVL-26-999999-X"); len(got) != 0 || got == nil {
		t.Error("For an unknown accession number must be an empty slice, not nil — the interface iterates it")
	}
	recent := log.Recent(2)
	if len(recent) != 2 || recent[0].Seq != 6 || recent[1].Seq != 5 {
		t.Errorf("Recent(2) = %v, want entries 6 then 5", seqsOf(recent))
	}
	if len(log.Recent(0)) != 0 || log.Recent(-1) == nil {
		t.Error("Recent of nothing is an empty slice")
	}
	if len(log.Recent(100)) != 6 {
		t.Error("Recent of more than there is returns everything")
	}
}

func seqsOf(events []ScanEvent) []int {
	out := make([]int, 0, len(events))
	for _, e := range events {
		out = append(out, e.Seq)
	}
	return out
}

func TestAppendTruncatesToTheSecondAndStoresUTC(t *testing.T) {
	log := &Log{}
	local := time.Date(2026, time.December, 15, 11, 30, 45, 123456789, time.FixedZone("IST", 5*3600+1800))
	written, err := log.Append(ScanEvent{At: local, Station: StationReceipt, Accepted: true})
	if err != nil {
		t.Fatal(err)
	}
	if written.At.Location() != time.UTC {
		t.Errorf("a stored timestamp must be UTC, got %v", written.At.Location())
	}
	if written.At.Nanosecond() != 0 {
		t.Errorf("a stored timestamp is to the second, got %v", written.At)
	}
	if got := written.At.Format(time.RFC3339); got != "2026-12-15T06:00:45Z" {
		t.Errorf("timestamp = %s, want 2026-12-15T06:00:45Z", got)
	}
}
