package custody

import (
	"strings"
	"testing"
	"time"
)

func newTestRegister(t *testing.T) *Register {
	t.Helper()
	r := New()
	if err := r.SetLab(Lab{Name: "Sri Venkateswara Diagnostics", Prefix: "SVL", RequireOperator: true}); err != nil {
		t.Fatal(err)
	}
	return r
}

// intake registers one patient with the tube types given and returns the
// tubes, failing the test if anything is refused.
func intake(t *testing.T, r *Register, name string, minutes int, types ...string) IntakeResult {
	t.Helper()
	req := IntakeRequest{Name: name, Sex: "F", AgeYears: 41, CollectedBy: "Asha", CollectedAt: at(minutes)}
	for _, code := range types {
		req.Tubes = append(req.Tubes, TubeRequest{TubeType: code, Tests: []string{"CBC"}})
	}
	got, err := r.Intake(req, at(minutes))
	if err != nil {
		t.Fatalf("Intake(%s): %v", name, err)
	}
	return got
}

func TestIntakeRegistersAPatientAndLabelsEveryTube(t *testing.T) {
	r := newTestRegister(t)
	got := intake(t, r, "Lakshmi Narayanan", 0, "serum", "edta")

	if got.Patient.ID != "P-000001" {
		t.Errorf("patient id = %q, want P-000001", got.Patient.ID)
	}
	if len(got.Tubes) != 2 {
		t.Fatalf("got %d tubes, want 2", len(got.Tubes))
	}
	if got.Tubes[0].Accession == got.Tubes[1].Accession {
		t.Fatal("two tubes from one draw must not share an accession number")
	}
	for _, tube := range got.Tubes {
		if tube.PatientID != got.Patient.ID {
			t.Errorf("tube %s is linked to %q, not to the patient just registered", tube.Accession, tube.PatientID)
		}
		if len(tube.Route) == 0 {
			t.Errorf("tube %s has no route", tube.Accession)
		}
	}
	// The serum tube is spun, the EDTA tube is not — and the route is frozen
	// onto the tube, not read from the live list.
	if len(got.Tubes[0].Route) != 4 || len(got.Tubes[1].Route) != 3 {
		t.Errorf("routes = %v and %v, want four stations for serum and three for EDTA",
			got.Tubes[0].Route, got.Tubes[1].Route)
	}
	if err := r.Verify(); err != nil {
		t.Fatalf("the register must verify after an intake: %v", err)
	}

	second := intake(t, r, "Sunil Kumar", 30, "serum")
	if second.Patient.ID != "P-000002" {
		t.Errorf("second patient id = %q, want P-000002", second.Patient.ID)
	}
	if second.Tubes[0].Accession == got.Tubes[0].Accession {
		t.Fatal("accession numbers must not repeat across intakes")
	}
}

func TestIntakeRefusals(t *testing.T) {
	cases := []struct {
		name string
		req  IntakeRequest
		says string
	}{
		{
			name: "no name",
			req:  IntakeRequest{Tubes: []TubeRequest{{TubeType: "serum"}}},
			says: "without the patient's name",
		},
		{
			name: "a name of only spaces",
			req:  IntakeRequest{Name: "   ", Tubes: []TubeRequest{{TubeType: "serum"}}},
			says: "without the patient's name",
		},
		{
			name: "no tubes",
			req:  IntakeRequest{Name: "Lakshmi Narayanan"},
			says: "nothing to label",
		},
		{
			name: "a tube type the laboratory does not have",
			req:  IntakeRequest{Name: "Lakshmi Narayanan", Tubes: []TubeRequest{{TubeType: "purple-top"}}},
			says: "not a tube type",
		},
		{
			name: "an impossible age",
			req:  IntakeRequest{Name: "Lakshmi Narayanan", AgeYears: 900, Tubes: []TubeRequest{{TubeType: "serum"}}},
			says: "not an age",
		},
		{
			name: "collected in the future",
			req: IntakeRequest{Name: "Lakshmi Narayanan", CollectedAt: at(600),
				Tubes: []TubeRequest{{TubeType: "serum"}}},
			says: "in the future",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newTestRegister(t)
			got, err := r.Intake(c.req, at(0))
			if err == nil {
				t.Fatalf("this intake should have been refused; it registered %s", got.Patient.ID)
			}
			if !strings.Contains(err.Error(), c.says) {
				t.Errorf("the refusal should mention %q; it says %q", c.says, err.Error())
			}
			// Nothing at all must have been written: a patient with no tube
			// is a patient somebody will attach the next loose tube to.
			if len(r.Patients) != 0 || len(r.Tubes) != 0 {
				t.Errorf("a refused intake wrote %d patients and %d tubes", len(r.Patients), len(r.Tubes))
			}
		})
	}
}

func TestIntakeRefusesWithoutWritingAnyTubeWhenOneTubeTypeIsBad(t *testing.T) {
	r := newTestRegister(t)
	_, err := r.Intake(IntakeRequest{
		Name:  "Lakshmi Narayanan",
		Tubes: []TubeRequest{{TubeType: "serum"}, {TubeType: "nonsense"}, {TubeType: "edta"}},
	}, at(0))
	if err == nil {
		t.Fatal("an intake with one bad tube type must be refused whole")
	}
	if len(r.Tubes) != 0 {
		t.Fatalf("the good tubes were written anyway: %d of them", len(r.Tubes))
	}
}

func TestLookupRefusesEveryWayItCanBeUncertain(t *testing.T) {
	r := newTestRegister(t)
	result := intake(t, r, "Lakshmi Narayanan", 0, "serum")
	good := result.Tubes[0].Accession

	// A number one character away from a registered tube. This is the case
	// the whole format exists for: without a check character it would be a
	// perfectly plausible number, and on a busy bench it would be the tube in
	// the next slot.
	oneOff := []byte(good)
	for i := len(oneOff) - 2; i >= 0; i-- {
		if oneOff[i] >= '0' && oneOff[i] <= '8' {
			oneOff[i]++
			break
		}
	}
	unregistered, err := FormatAccession("SVL", 26, 900001)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name     string
		scanned  string
		wantCode string
	}{
		{"as printed", good, ""},
		{"without its dashes, as the barcode carries it", strings.ReplaceAll(good, "-", ""), ""},
		{"one character different", string(oneOff), RefusedCheckCharacter},
		{"nothing scanned", "", RefusedUnreadable},
		{"a line of rubbish", "QR-CODE-FROM-ANOTHER-TOOL", RefusedUnreadable},
		{"a valid number nobody registered", unregistered.Text, RefusedUnknownTube},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tube, err := r.Lookup(c.scanned)
			if c.wantCode == "" {
				if err != nil {
					t.Fatalf("Lookup(%q): %v", c.scanned, err)
				}
				if tube.Accession != good {
					t.Errorf("Lookup(%q) = %q, want %q", c.scanned, tube.Accession, good)
				}
				return
			}
			if err == nil {
				t.Fatalf("Lookup(%q) returned tube %q; it must refuse rather than return the nearest match", c.scanned, tube.Accession)
			}
			refusal, ok := AsRefusal(err)
			if !ok {
				t.Fatalf("Lookup(%q) returned a plain error: %v", c.scanned, err)
			}
			if refusal.Code != c.wantCode {
				t.Errorf("Lookup(%q) refused with %q, want %q (%s)", c.scanned, refusal.Code, c.wantCode, refusal.Reason)
			}
			if tube.Accession != "" {
				t.Error("a refused lookup must not also hand back a tube")
			}
		})
	}
}

func TestTwoTubesWhoseBarcodesDifferByOneCharacterCannotBothExist(t *testing.T) {
	// Two tubes in the same rack, numbers one apart, are the classic
	// mix-up. The check character means their printed numbers always differ
	// in at least two characters, and the one-character version of either
	// resolves to neither.
	r := newTestRegister(t)
	first := intake(t, r, "Lakshmi Narayanan", 0, "serum").Tubes[0].Accession
	second := intake(t, r, "Sunil Kumar", 5, "serum").Tubes[0].Accession

	if countDifferences(first, second) < 2 {
		t.Fatalf("%s and %s differ in only one character", first, second)
	}

	// Walk every single-character variant of the first tube's number and
	// check that none of them resolves to the second tube — or to anything.
	alphabet := base36 + string(checkSupplementary)
	runes := []byte(first)
	for i := range runes {
		if runes[i] == '-' {
			continue
		}
		original := runes[i]
		for j := 0; j < len(alphabet); j++ {
			if alphabet[j] == original {
				continue
			}
			runes[i] = alphabet[j]
			tube, err := r.Lookup(string(runes))
			if err == nil {
				t.Fatalf("%s is one character from %s and resolved to tube %s", string(runes), first, tube.Accession)
			}
		}
		runes[i] = original
	}
}

func TestPatientOfRefusesABrokenLink(t *testing.T) {
	r := newTestRegister(t)
	tube := intake(t, r, "Lakshmi Narayanan", 0, "serum").Tubes[0]

	// Simulate a data file whose patient record has gone — the one case
	// where the tool must refuse to say anything at all about the sample.
	r.Patients = []Patient{}
	_, err := r.PatientOf(tube)
	if err == nil {
		t.Fatal("a tube whose patient record is missing must be refused, not reported against an empty patient")
	}
	refusal, ok := AsRefusal(err)
	if !ok || refusal.Code != RefusedAmbiguous {
		t.Fatalf("want an ambiguous refusal, got %v", err)
	}
	if _, err := r.Identify(tube.Accession, StationReceipt); err == nil {
		t.Fatal("Identify must refuse a tube it cannot name a patient for")
	}
	if err := r.Verify(); err == nil {
		t.Fatal("Verify must notice a tube whose patient is not on the register")
	}
}

func TestIdentifyPredictsWhetherAScanWouldBeAccepted(t *testing.T) {
	r := newTestRegister(t)
	tube := intake(t, r, "Lakshmi Narayanan", 0, "serum").Tubes[0]

	got, err := r.Identify(tube.Accession, StationReceipt)
	if err != nil {
		t.Fatal(err)
	}
	if !got.WouldAccept {
		t.Error("receipt should be accepted on a fresh tube")
	}
	if got.Patient.Name != "Lakshmi Narayanan" {
		t.Errorf("patient = %q", got.Patient.Name)
	}
	if !strings.Contains(got.Describe, "41 yr") {
		t.Errorf("the line a technician reads should carry the age: %q", got.Describe)
	}

	ahead, err := r.Identify(tube.Accession, StationAnalyser)
	if err != nil {
		t.Fatal(err)
	}
	if ahead.WouldAccept {
		t.Error("the analyser should not be accepted before receipt and the centrifuge")
	}
	if ahead.WouldRefuseBy == nil || ahead.WouldRefuseBy.Code != RefusedOutOfOrder {
		t.Errorf("want an out-of-order prediction, got %+v", ahead.WouldRefuseBy)
	}

	// With no station named, nothing is predicted either way.
	plain, err := r.Identify(tube.Accession, "")
	if err != nil {
		t.Fatal(err)
	}
	if plain.WouldAccept || plain.WouldRefuseBy != nil {
		t.Error("with no station asked about, no acceptance should be predicted")
	}
}

func TestRecordWritesRefusedScansToTheLogAndStillReturnsAnError(t *testing.T) {
	r := newTestRegister(t)
	tube := intake(t, r, "Lakshmi Narayanan", 0, "serum").Tubes[0]

	// Out of order: the analyser before the centrifuge.
	result, err := r.Record(ScanRequest{Scanned: tube.Accession, Station: "analyser", Operator: "Ravi"}, at(10))
	if err == nil {
		t.Fatal("this scan should have been refused")
	}
	if result.Accepted {
		t.Fatal("a refused scan must not report itself accepted")
	}
	if result.Refusal == nil || result.Refusal.Reason == "" {
		t.Fatal("a refused scan must carry a reason")
	}
	if result.Event.Seq == 0 {
		t.Fatal("a refused scan still belongs in the custody log")
	}
	if r.Log.Len() != 1 {
		t.Fatalf("log has %d entries, want the refused scan in it", r.Log.Len())
	}
	if r.Log.Events[0].Accepted {
		t.Error("the logged entry should say it was refused")
	}
	// And the refusal must not have moved the tube along.
	if state := r.StateOf(tube); state.Next != StationReceipt || len(state.Done) != 0 {
		t.Errorf("a refused scan moved the tube to %q with %d stations done", state.Next, len(state.Done))
	}
}

func TestRecordWalksATubeThroughItsWholeRoute(t *testing.T) {
	r := newTestRegister(t)
	tube := intake(t, r, "Lakshmi Narayanan", 0, "serum").Tubes[0]
	for i, station := range []string{"receipt", "centrifuge", "analyser", "report"} {
		result, err := r.Record(ScanRequest{Scanned: tube.Accession, Station: station, Operator: "Asha"}, at(10+i*10))
		if err != nil {
			t.Fatalf("scan at %s: %v", station, err)
		}
		if !result.Accepted {
			t.Fatalf("scan at %s was not accepted", station)
		}
		if result.Patient == nil || result.Patient.Name != "Lakshmi Narayanan" {
			t.Errorf("an accepted scan should name the patient; got %+v", result.Patient)
		}
		if result.State == nil {
			t.Fatal("an accepted scan should return the state it produced")
		}
	}
	final := r.StateOf(tube)
	if !final.Complete {
		t.Error("the tube should be complete")
	}
	if err := r.Verify(); err != nil {
		t.Fatalf("Verify after a full route: %v", err)
	}
}

func TestRecordRefusalsThatNeverReachTheLog(t *testing.T) {
	cases := []struct {
		name string
		req  ScanRequest
		says string
	}{
		{"no station", ScanRequest{Scanned: "SVL-26-000001-X"}, "not a station"},
		{"a station that does not exist", ScanRequest{Scanned: "x", Station: "fridge"}, "not a station"},
		{"no operator when the laboratory requires one", ScanRequest{Scanned: "x", Station: "receipt"}, "who did it"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newTestRegister(t)
			result, err := r.Record(c.req, at(0))
			if err == nil {
				t.Fatal("this scan should have been refused")
			}
			if !strings.Contains(err.Error(), c.says) {
				t.Errorf("the refusal should mention %q; it says %q", c.says, err.Error())
			}
			if r.Log.Len() != 0 {
				t.Error("the tool does not know enough about this scan to write a meaningful entry, so it should write none")
			}
			if result.Event.Seq != 0 {
				t.Error("nothing was written, so the result must not carry an entry")
			}
		})
	}
}

func TestRejectingASampleNeedsAReasonFromTheLaboratorysOwnList(t *testing.T) {
	r := newTestRegister(t)
	tube := intake(t, r, "Lakshmi Narayanan", 0, "serum").Tubes[0]

	if _, err := r.Record(ScanRequest{Scanned: tube.Accession, Station: "reject", Operator: "Asha"}, at(5)); err == nil {
		t.Fatal("a rejection with no reason must be refused")
	}
	if _, err := r.Record(ScanRequest{Scanned: tube.Accession, Station: "reject", Operator: "Asha", Reason: "it looked funny"}, at(6)); err == nil {
		t.Fatal("a rejection reason that is not on the list must be refused")
	}
	result, err := r.Record(ScanRequest{Scanned: tube.Accession, Station: "reject", Operator: "Asha",
		Reason: "haemolysed", Note: "visibly pink after spinning"}, at(7))
	if err != nil {
		t.Fatalf("a rejection with a listed reason: %v", err)
	}
	if !result.Accepted {
		t.Fatal("the rejection should have been accepted")
	}
	state := r.StateOf(tube)
	if !state.Rejected || state.RejectReason != "haemolysed" {
		t.Errorf("state = %+v, want rejected as haemolysed", state)
	}
	// And nothing more happens to it.
	if _, err := r.Record(ScanRequest{Scanned: tube.Accession, Station: "centrifuge", Operator: "Asha"}, at(20)); err == nil {
		t.Fatal("a rejected sample must not be scannable anywhere")
	}

	summary := r.Rejections()
	if len(summary) != 1 || summary[0].Reason != "haemolysed" || summary[0].Count != 1 {
		t.Errorf("rejection summary = %+v", summary)
	}
}

func TestReceiptDelayUsesTheLaboratorysOwnLimit(t *testing.T) {
	r := newTestRegister(t)
	// Collected at minute 0, received four hours later.
	tube := intake(t, r, "Lakshmi Narayanan", 0, "serum").Tubes[0]

	result, err := r.Record(ScanRequest{Scanned: tube.Accession, Station: "receipt", Operator: "Asha"}, at(240))
	if err != nil {
		t.Fatal(err)
	}
	if result.ReceiptDelayHours < 3.9 || result.ReceiptDelayHours > 4.1 {
		t.Errorf("receipt delay = %.2f hours, want about 4", result.ReceiptDelayHours)
	}
	if result.DelayExceeded {
		t.Error("with no limit set the tool must say nothing about delay — there is no universal figure")
	}

	// Now set a limit and do it again with a fresh tube.
	if err := r.SetLab(Lab{Name: "Sri Venkateswara Diagnostics", Prefix: "SVL", RequireOperator: true, MaxReceiptDelayHours: 2}); err != nil {
		t.Fatal(err)
	}
	second := intake(t, r, "Sunil Kumar", 240, "serum").Tubes[0]
	late, err := r.Record(ScanRequest{Scanned: second.Accession, Station: "receipt", Operator: "Asha"}, at(480))
	if err != nil {
		t.Fatal(err)
	}
	if !late.DelayExceeded {
		t.Error("four hours against a two-hour limit should be flagged")
	}
}

func TestSettingsRefusals(t *testing.T) {
	r := newTestRegister(t)
	for _, lab := range []Lab{
		{Prefix: ""},
		{Prefix: "TOOLONG"},
		{Prefix: "L4B"},
		{Prefix: "SVL", MaxReceiptDelayHours: -1},
		{Prefix: "SVL", MaxReceiptDelayHours: 99999},
	} {
		if err := r.SetLab(lab); err == nil {
			t.Errorf("SetLab(%+v) should be refused", lab)
		}
	}
	if r.Lab.Prefix != "SVL" {
		t.Errorf("a refused settings change must leave the settings alone; prefix is now %q", r.Lab.Prefix)
	}
}

func TestTubeTypeValidation(t *testing.T) {
	cases := []struct {
		name string
		in   TubeType
		ok   bool
	}{
		{"a sound type", TubeType{Code: "plain", Label: "Plain tube", Route: []Station{StationReceipt, StationAnalyser}}, true},
		{"no code", TubeType{Label: "Plain tube", Route: []Station{StationReceipt}}, false},
		{"no label", TubeType{Code: "plain", Route: []Station{StationReceipt}}, false},
		{"no route", TubeType{Code: "plain", Label: "Plain tube"}, false},
		{"a route that does not start at receipt", TubeType{Code: "plain", Label: "Plain tube",
			Route: []Station{StationAnalyser, StationReport}}, false},
		{"a station twice", TubeType{Code: "plain", Label: "Plain tube",
			Route: []Station{StationReceipt, StationAnalyser, StationAnalyser}}, false},
		{"reject on the route", TubeType{Code: "plain", Label: "Plain tube",
			Route: []Station{StationReceipt, StationReject}}, false},
		{"a station that does not exist", TubeType{Code: "plain", Label: "Plain tube",
			Route: []Station{StationReceipt, "fridge"}}, false},
		{"a code with spaces", TubeType{Code: "pl ain", Label: "Plain tube", Route: []Station{StationReceipt}}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := c.in.Normalise().Validate()
			if c.ok && err != nil {
				t.Errorf("should be accepted: %v", err)
			}
			if !c.ok && err == nil {
				t.Error("should be refused")
			}
		})
	}
}

func TestChangingATubeTypeDoesNotRewriteWhereASampleHasBeen(t *testing.T) {
	r := newTestRegister(t)
	tube := intake(t, r, "Lakshmi Narayanan", 0, "edta").Tubes[0]
	if _, err := r.Record(ScanRequest{Scanned: tube.Accession, Station: "receipt", Operator: "Asha"}, at(5)); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Record(ScanRequest{Scanned: tube.Accession, Station: "analyser", Operator: "Ravi"}, at(20)); err != nil {
		t.Fatal(err)
	}

	// Somebody now decides EDTA tubes should be spun after all. The tube
	// already on the bench must keep the route it was registered with,
	// otherwise its analyser scan becomes retrospectively out of order.
	if err := r.PutTubeType(TubeType{Code: "edta", Label: "EDTA whole blood",
		Route: []Station{StationReceipt, StationCentrifuge, StationAnalyser, StationReport}}); err != nil {
		t.Fatal(err)
	}
	state := r.StateOf(tube)
	if len(state.Route) != 3 {
		t.Fatalf("the tube's route changed under it: %v", state.Route)
	}
	if state.Next != StationReport {
		t.Errorf("next = %q, want the tube to carry on from where it was", state.Next)
	}
	if err := r.Verify(); err != nil {
		t.Fatalf("Verify: %v", err)
	}

	// A tube registered after the change does take the new route.
	fresh := intake(t, r, "Sunil Kumar", 60, "edta").Tubes[0]
	if len(fresh.Route) != 4 {
		t.Errorf("a tube registered after the change should take the new route, got %v", fresh.Route)
	}
}

func TestRemoveTubeType(t *testing.T) {
	r := newTestRegister(t)
	before := len(r.TubeTypes)
	if err := r.RemoveTubeType("urine"); err != nil {
		t.Fatal(err)
	}
	if len(r.TubeTypes) != before-1 {
		t.Errorf("tube types = %d, want %d", len(r.TubeTypes), before-1)
	}
	if err := r.RemoveTubeType("urine"); err == nil {
		t.Error("removing a type that is not there should be refused")
	}
	r.TubeTypes = r.TubeTypes[:1]
	if err := r.RemoveTubeType(r.TubeTypes[0].Code); err == nil {
		t.Error("the last tube type must not be removable")
	}
}

func TestNextSerialSkipsNothingAndRepeatsNothing(t *testing.T) {
	r := newTestRegister(t)
	year := at(0).Year() % 100
	if got := r.NextSerial(year); got != 1 {
		t.Errorf("an empty register starts at serial 1, got %d", got)
	}
	intake(t, r, "A", 0, "serum", "edta", "citrate")
	if got := r.NextSerial(year); got != 4 {
		t.Errorf("after three tubes the next serial is 4, got %d", got)
	}
	// Another laboratory's numbers in the file must not move our counter.
	other, err := FormatAccession("ZZZ", year, 5000)
	if err != nil {
		t.Fatal(err)
	}
	r.Tubes = append(r.Tubes, Tube{Accession: other.Text, PatientID: "P-000001", Route: wholeRoute})
	if got := r.NextSerial(year); got != 4 {
		t.Errorf("another laboratory's serial moved our counter to %d", got)
	}
}

func TestVerifyCatchesABrokenRegister(t *testing.T) {
	cases := []struct {
		name   string
		break_ func(r *Register)
		says   string
	}{
		{
			name:   "two tubes under one accession number",
			break_: func(r *Register) { r.Tubes = append(r.Tubes, r.Tubes[0]) },
			says:   "two tubes are filed",
		},
		{
			name:   "an accession number that no longer checks out",
			break_: func(r *Register) { r.Tubes[0].Accession = "SVL-26-000137-Z" },
			says:   "valid accession number",
		},
		{
			name:   "a tube with no route",
			break_: func(r *Register) { r.Tubes[0].Route = nil },
			says:   "no route",
		},
		{
			name:   "two patients with one identifier",
			break_: func(r *Register) { r.Patients = append(r.Patients, r.Patients[0]) },
			says:   "share the identifier",
		},
		{
			name:   "a patient with no identifier",
			break_: func(r *Register) { r.Patients[0].ID = "" },
			says:   "no identifier",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newTestRegister(t)
			intake(t, r, "Lakshmi Narayanan", 0, "serum")
			if err := r.Verify(); err != nil {
				t.Fatalf("the register should start sound: %v", err)
			}
			c.break_(r)
			err := r.Verify()
			if err == nil {
				t.Fatalf("Verify did not notice: %s", c.name)
			}
			if !strings.Contains(err.Error(), c.says) {
				t.Errorf("the complaint should contain %q; it says %q", c.says, err.Error())
			}
		})
	}
}

func TestVerifyCatchesAScanOfATubeThatIsNotRegistered(t *testing.T) {
	r := newTestRegister(t)
	tube := intake(t, r, "Lakshmi Narayanan", 0, "serum").Tubes[0]
	if _, err := r.Record(ScanRequest{Scanned: tube.Accession, Station: "receipt", Operator: "Asha"}, at(5)); err != nil {
		t.Fatal(err)
	}
	r.Tubes = []Tube{}
	if err := r.Verify(); err == nil {
		t.Fatal("a custody log holding scans of a tube that is not registered must be reported")
	}
}

func TestAnonymousScanningIsPossibleButHasToBeChosen(t *testing.T) {
	r := New()
	if !r.Lab.RequireOperator {
		t.Fatal("a custody log should name who handled the sample by default")
	}
	if err := r.SetLab(Lab{Prefix: "SVL", RequireOperator: false}); err != nil {
		t.Fatal(err)
	}
	tube := intake(t, r, "Lakshmi Narayanan", 0, "serum").Tubes[0]
	if _, err := r.Record(ScanRequest{Scanned: tube.Accession, Station: "receipt"}, at(5)); err != nil {
		t.Fatalf("with the requirement off, an unnamed scan should be accepted: %v", err)
	}
}

func TestNormaliseFillsInWhatAHandEditedFileLeftOut(t *testing.T) {
	r := &Register{}
	r.Normalise()
	if r.Lab.Prefix == "" || r.Patients == nil || r.Tubes == nil || r.Log.Events == nil {
		t.Fatalf("Normalise left nils behind: %+v", r)
	}
	if len(r.TubeTypes) == 0 || len(r.RejectReasons) == 0 {
		t.Error("Normalise should restore the starting tube types and rejection reasons")
	}
	if err := r.Verify(); err != nil {
		t.Errorf("an empty normalised register should verify: %v", err)
	}
}

func TestBoardOrdersTheWorstFirst(t *testing.T) {
	r := newTestRegister(t)
	clean := intake(t, r, "Clean Case", 0, "serum").Tubes[0]
	troubled := intake(t, r, "Troubled Case", 0, "serum").Tubes[0]
	spoiled := intake(t, r, "Rejected Case", 0, "serum").Tubes[0]

	if _, err := r.Record(ScanRequest{Scanned: clean.Accession, Station: "receipt", Operator: "Asha"}, at(5)); err != nil {
		t.Fatal(err)
	}
	// A refused scan on the troubled tube.
	if _, err := r.Record(ScanRequest{Scanned: troubled.Accession, Station: "analyser", Operator: "Ravi"}, at(6)); err == nil {
		t.Fatal("expected a refusal")
	}
	if _, err := r.Record(ScanRequest{Scanned: spoiled.Accession, Station: "reject", Operator: "Asha", Reason: "clotted"}, at(7)); err != nil {
		t.Fatal(err)
	}

	rows := r.Board(at(60))
	if len(rows) != 3 {
		t.Fatalf("board has %d rows, want 3", len(rows))
	}
	if rows[0].Status != "rejected" {
		t.Errorf("the rejected tube should come first, got %q", rows[0].Status)
	}
	if rows[1].Status != "attention" {
		t.Errorf("the tube that was refused should come next, got %q", rows[1].Status)
	}
	if rows[2].Status != "waiting" {
		t.Errorf("the ordinary tube comes last, got %q", rows[2].Status)
	}
	for _, row := range rows {
		if !row.Linked || row.Patient == "" {
			t.Errorf("row %s has no patient", row.Tube.Accession)
		}
	}
	counts := Summarise(rows)
	if counts.Tubes != 3 || counts.Rejected != 1 || counts.Attention != 1 || counts.Waiting != 1 || counts.Refusals != 1 {
		t.Errorf("counts = %+v", counts)
	}

	// A broken link sorts above everything, loudly.
	r.Patients = r.Patients[1:]
	broken := r.Board(at(60))
	if broken[0].Linked || broken[0].Status != "unlinked" {
		t.Errorf("an unlinked tube must come first and be marked; got %q linked=%v", broken[0].Status, broken[0].Linked)
	}
	if Summarise(broken).Unlinked != 1 {
		t.Error("an unlinked tube should be counted")
	}
}

func TestChainReportsTheHeadHash(t *testing.T) {
	r := newTestRegister(t)
	if status := r.Chain(); !status.Intact || status.Entries != 0 || status.Head != "" {
		t.Errorf("an empty register's chain = %+v", status)
	}
	tube := intake(t, r, "Lakshmi Narayanan", 0, "serum").Tubes[0]
	if _, err := r.Record(ScanRequest{Scanned: tube.Accession, Station: "receipt", Operator: "Asha"}, at(5)); err != nil {
		t.Fatal(err)
	}
	status := r.Chain()
	if !status.Intact || status.Entries != 1 || len(status.Head) != 64 {
		t.Errorf("chain = %+v, want one entry and a 64-character head", status)
	}
	r.Log.Events[0].Operator = "Somebody Else"
	if broken := r.Chain(); broken.Intact || broken.Problem == "" {
		t.Errorf("an edited log must report itself broken, with a reason; got %+v", broken)
	}
}

func TestBackDatedScanIsRefusedAndLeavesTheLogAlone(t *testing.T) {
	r := newTestRegister(t)
	tube := intake(t, r, "Lakshmi Narayanan", 0, "serum").Tubes[0]
	if _, err := r.Record(ScanRequest{Scanned: tube.Accession, Station: "receipt", Operator: "Asha"}, at(100)); err != nil {
		t.Fatal(err)
	}
	// The machine's clock steps backwards.
	result, err := r.Record(ScanRequest{Scanned: tube.Accession, Station: "centrifuge", Operator: "Asha"}, at(90))
	if err == nil {
		t.Fatal("a scan timestamped before the last entry must be refused")
	}
	refusal, ok := AsRefusal(err)
	if !ok || refusal.Code != RefusedBackDated {
		t.Fatalf("want a back-dated refusal, got %v", err)
	}
	if !strings.Contains(refusal.Reason, "clock") {
		t.Errorf("the refusal should point at the clock: %q", refusal.Reason)
	}
	if r.Log.Len() != 1 || result.Event.Seq != 0 {
		t.Error("nothing should have been written")
	}
}

func TestCSVExportsKeepPatientDetailsOutOfTheCustodyLog(t *testing.T) {
	r := newTestRegister(t)
	tube := intake(t, r, "Lakshmi Narayanan", 0, "serum").Tubes[0]
	if _, err := r.Record(ScanRequest{Scanned: tube.Accession, Station: "receipt", Operator: "Asha"}, at(5)); err != nil {
		t.Fatal(err)
	}

	var log strings.Builder
	if err := WriteLogCSV(&log, &r.Log); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(log.String(), "Lakshmi") {
		t.Error("the custody log export must carry no patient name: a laboratory has to be able to hand it over")
	}
	if !strings.Contains(log.String(), tube.Accession) || !strings.Contains(log.String(), "receipt") {
		t.Errorf("the custody log export is missing its own content:\n%s", log.String())
	}

	var tubes strings.Builder
	if err := WriteTubeCSV(&tubes, r, at(60)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(tubes.String(), "Lakshmi Narayanan") {
		t.Error("the tube register export is the one that carries names")
	}
	if !strings.Contains(tubes.String(), "receipt>centrifuge>analyser>report") {
		t.Errorf("the tube register should show the route:\n%s", tubes.String())
	}
}

func TestStationParsingAndLabels(t *testing.T) {
	for _, station := range AllStations() {
		got, err := ParseStation(strings.ToUpper(string(station)) + " ")
		if err != nil {
			t.Errorf("ParseStation(%q): %v", station, err)
		}
		if got != station {
			t.Errorf("ParseStation(%q) = %q", station, got)
		}
		if station.Label() == "" {
			t.Errorf("station %q has no label", station)
		}
	}
	for _, bad := range []string{"", "fridge", "centrifuge2", "report "} {
		if bad == "report " {
			continue // trailing space is trimmed, and that is deliberate
		}
		if _, err := ParseStation(bad); err == nil {
			t.Errorf("ParseStation(%q) should be refused", bad)
		}
	}
	if RouteText(nil) != "no route" {
		t.Error("an empty route should read as one")
	}
	if !strings.Contains(RouteText(serumRoute), "→") {
		t.Errorf("RouteText = %q", RouteText(serumRoute))
	}
}

func TestIntakeDefaultsCollectionTimeToNow(t *testing.T) {
	r := newTestRegister(t)
	got, err := r.Intake(IntakeRequest{Name: "Lakshmi Narayanan", Tubes: []TubeRequest{{TubeType: "serum"}}}, at(42))
	if err != nil {
		t.Fatal(err)
	}
	if !got.Tubes[0].CollectedAt.Equal(at(42).Truncate(time.Second)) {
		t.Errorf("collected at %v, want the moment of registration", got.Tubes[0].CollectedAt)
	}
}
