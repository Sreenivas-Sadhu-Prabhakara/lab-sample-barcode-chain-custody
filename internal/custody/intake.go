package custody

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Registration and scanning: the only two things that write to a register.

// A TubeRequest is one tube to be drawn and labelled.
type TubeRequest struct {
	TubeType string   `json:"tubeType"`
	Tests    []string `json:"tests"`
}

// An IntakeRequest registers a patient and the tubes drawn from them in one
// go, because that is one act at the counter and splitting it would allow a
// patient with no tubes or a tube with no patient to exist in between.
type IntakeRequest struct {
	Name        string        `json:"name"`
	Sex         string        `json:"sex"`
	AgeYears    int           `json:"ageYears"`
	Phone       string        `json:"phone"`
	Referrer    string        `json:"referrer"`
	Note        string        `json:"note"`
	CollectedAt time.Time     `json:"collectedAt"`
	CollectedBy string        `json:"collectedBy"`
	Tubes       []TubeRequest `json:"tubes"`
}

// An IntakeResult is what to print.
type IntakeResult struct {
	Patient Patient `json:"patient"`
	Tubes   []Tube  `json:"tubes"`
}

// Intake registers a patient and their tubes, allocating an accession number
// with a check character to each tube and freezing that tube's route.
//
// It refuses rather than half-registers: if any tube in the request is bad,
// nothing at all is written. A patient on the register with no tube is a
// patient somebody will attach the next loose tube to.
func (r *Register) Intake(in IntakeRequest, now time.Time) (IntakeResult, error) {
	now = now.UTC().Truncate(time.Second)
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return IntakeResult{}, refuse(RefusedInvalid, "",
			"a sample cannot be registered without the patient's name. This is the one field the tool will not do without, because it is the field the whole custody trail is for")
	}
	if in.AgeYears < 0 || in.AgeYears > 130 {
		return IntakeResult{}, refuse(RefusedInvalid, strconv.Itoa(in.AgeYears),
			"%d is not an age in years", in.AgeYears)
	}
	if len(in.Tubes) == 0 {
		return IntakeResult{}, refuse(RefusedInvalid, name,
			"no tubes were asked for, so there is nothing to label")
	}
	collected := in.CollectedAt.UTC().Truncate(time.Second)
	if collected.IsZero() {
		collected = now
	}
	if collected.After(now) {
		return IntakeResult{}, refuse(RefusedInvalid, collected.Format(time.RFC3339),
			"the collection time %s is in the future; check the date on the form", collected.Format(time.RFC3339))
	}
	if err := validPrefix(r.Lab.Prefix); err != nil {
		return IntakeResult{}, err
	}

	// Resolve and validate every tube type before anything is written.
	year := now.Year() % 100
	serial := r.NextSerial(year)
	tubes := make([]Tube, 0, len(in.Tubes))
	for i, req := range in.Tubes {
		tubeType, err := r.TubeTypeByCode(req.TubeType)
		if err != nil {
			return IntakeResult{}, err
		}
		if err := tubeType.Validate(); err != nil {
			return IntakeResult{}, err
		}
		if serial+i > AccessionMaxSerial {
			return IntakeResult{}, refuse(RefusedInvalid, strconv.Itoa(serial+i),
				"the serials for 20%02d are used up at %d; a new year or a new laboratory code is needed", year, AccessionMaxSerial)
		}
		acc, err := FormatAccession(r.Lab.Prefix, year, serial+i)
		if err != nil {
			return IntakeResult{}, err
		}
		if _, taken := r.FindTube(acc.Text); taken {
			return IntakeResult{}, refuse(RefusedAmbiguous, acc.Text,
				"accession number %s is already in use; the tool will not issue it twice", acc.Text)
		}
		tests := []string{}
		for _, t := range req.Tests {
			if t = strings.TrimSpace(t); t != "" {
				tests = append(tests, t)
			}
		}
		tubes = append(tubes, Tube{
			Accession:    acc.Text,
			TubeType:     tubeType.Code,
			TubeLabel:    tubeType.Label,
			Cap:          tubeType.Cap,
			Route:        append([]Station{}, tubeType.Route...),
			Tests:        tests,
			CollectedAt:  collected,
			CollectedBy:  strings.TrimSpace(in.CollectedBy),
			RegisteredAt: now,
		})
	}

	patient := Patient{
		ID:           r.nextPatientID(),
		Name:         name,
		Sex:          strings.TrimSpace(in.Sex),
		AgeYears:     in.AgeYears,
		Phone:        strings.TrimSpace(in.Phone),
		Referrer:     strings.TrimSpace(in.Referrer),
		Note:         strings.TrimSpace(in.Note),
		RegisteredAt: now,
		RegisteredBy: strings.TrimSpace(in.CollectedBy),
	}
	for i := range tubes {
		tubes[i].PatientID = patient.ID
	}
	r.Patients = append(r.Patients, patient)
	r.Tubes = append(r.Tubes, tubes...)
	return IntakeResult{Patient: patient, Tubes: tubes}, nil
}

// nextPatientID is one past the highest already issued, so it cannot collide
// with a record that is still there — and nothing is ever removed.
func (r *Register) nextPatientID() string {
	highest := 0
	for _, p := range r.Patients {
		n, err := strconv.Atoi(strings.TrimPrefix(p.ID, "P-"))
		if err == nil && n > highest {
			highest = n
		}
	}
	return fmt.Sprintf("P-%06d", highest+1)
}

// A ScanRequest is one scan arriving from a barcode reader or a keyboard.
type ScanRequest struct {
	// Scanned is what the reader sent, untouched.
	Scanned  string `json:"scanned"`
	Station  string `json:"station"`
	Operator string `json:"operator"`
	// Reason is the rejection reason code, required at the reject station.
	Reason string `json:"reason"`
	Note   string `json:"note"`
}

// A ScanResult is what happened, whether or not it was accepted.
type ScanResult struct {
	// Event is the entry as written to the log — present even when the scan
	// was refused, because the refusal is itself part of the record.
	Event    ScanEvent `json:"event"`
	Accepted bool      `json:"accepted"`
	Refusal  *Refusal  `json:"refusal,omitempty"`
	// Patient and State are filled in only when the tube was identified.
	Patient  *Patient   `json:"patient,omitempty"`
	Describe string     `json:"describe,omitempty"`
	Tube     *Tube      `json:"tube,omitempty"`
	State    *TubeState `json:"state,omitempty"`
	// ReceiptDelayHours is how long the sample took to reach the laboratory,
	// on an accepted receipt scan. DelayExceeded compares it with the
	// laboratory's own limit, which is nought — not set — until somebody sets
	// it. Check current rules: there is no universal figure.
	ReceiptDelayHours float64 `json:"receiptDelayHours,omitempty"`
	DelayExceeded     bool    `json:"delayExceeded,omitempty"`
}

// Record is the scan path, and the one place in the tool where a refusal is
// still written down.
//
// It returns the result and the refusal together, and both matter: the caller
// needs the logged entry to show the operator what was recorded, and the error
// so that nothing downstream treats a refused scan as a scan. A caller that
// ignores the error gets a result whose Accepted is false and whose Refusal is
// set, so there is no path by which a refusal becomes a quiet success.
//
// Three things are refused without being logged, because the tool does not
// know enough about them to write a meaningful entry: a scan at no station or
// an unknown one, a scan with no operator when the laboratory requires one,
// and a scan timestamped before the last entry in the log.
func (r *Register) Record(in ScanRequest, now time.Time) (ScanResult, error) {
	station, err := ParseStation(in.Station)
	if err != nil {
		return ScanResult{}, err
	}
	operator := strings.TrimSpace(in.Operator)
	if r.Lab.RequireOperator && operator == "" {
		return ScanResult{}, refuse(RefusedInvalid, in.Scanned,
			"this laboratory requires every scan to name who did it. Turn that off under Settings if you really want an anonymous custody log")
	}

	event := ScanEvent{
		At:       now.UTC().Truncate(time.Second),
		Scanned:  in.Scanned,
		Station:  station,
		Operator: operator,
		Note:     strings.TrimSpace(in.Note),
	}

	var decision error
	var tube Tube
	var patient Patient
	var state TubeState

	tube, decision = r.Lookup(in.Scanned)
	if decision == nil {
		event.Accession = tube.Accession
		patient, decision = r.PatientOf(tube)
	}
	if decision == nil {
		state = r.StateOf(tube)
		decision = EvaluateScan(state, station)
	}
	if decision == nil && station == StationReject {
		reason, err := r.rejectReason(in.Reason)
		if err != nil {
			decision = err
		} else {
			event.Reason = reason.Code
		}
	}

	if decision != nil {
		ref, ok := AsRefusal(decision)
		if !ok {
			ref = NewRefusal(RefusedInvalid, in.Scanned, decision.Error())
		}
		event.Accepted = false
		event.Refusal = ref
	} else {
		event.Accepted = true
	}

	written, appendErr := r.Log.Append(event)
	if appendErr != nil {
		return ScanResult{}, appendErr
	}

	out := ScanResult{Event: written, Accepted: written.Accepted, Refusal: written.Refusal}
	if event.Accession != "" {
		copyTube := tube
		out.Tube = &copyTube
		if patient.ID != "" {
			copyPatient := patient
			out.Patient = &copyPatient
			out.Describe = patient.Describe()
		}
		replayed := r.StateOf(tube)
		out.State = &replayed
	}
	if written.Accepted && station == StationReceipt && !tube.CollectedAt.IsZero() {
		out.ReceiptDelayHours = written.At.Sub(tube.CollectedAt).Hours()
		if out.ReceiptDelayHours < 0 {
			out.ReceiptDelayHours = 0
		}
		limit := float64(r.Lab.MaxReceiptDelayHours)
		out.DelayExceeded = limit > 0 && out.ReceiptDelayHours > limit
	}
	return out, decision
}

// rejectReason insists that a rejection says why. "Rejected" with no reason is
// the kind of entry that makes a rejection register useless at the exact
// moment somebody needs to know how often samples arrive clotted.
func (r *Register) rejectReason(code string) (RejectReason, error) {
	code = strings.ToLower(strings.TrimSpace(code))
	if code == "" {
		return RejectReason{}, refuse(RefusedInvalid, "",
			"a rejection has to say why. Pick one of the laboratory's rejection reasons")
	}
	for _, reason := range r.RejectReasons {
		if reason.Code == code {
			return reason, nil
		}
	}
	codes := make([]string, 0, len(r.RejectReasons))
	for _, reason := range r.RejectReasons {
		codes = append(codes, reason.Code)
	}
	return RejectReason{}, refuse(RefusedInvalid, code,
		"%q is not one of this laboratory's rejection reasons; they are %s", code, strings.Join(codes, ", "))
}

// SetLab saves the settings, refusing a laboratory code that could not
// produce a valid accession number.
func (r *Register) SetLab(in Lab) error {
	in.Name = strings.TrimSpace(in.Name)
	in.Prefix = strings.ToUpper(strings.TrimSpace(in.Prefix))
	if err := validPrefix(in.Prefix); err != nil {
		return err
	}
	if in.MaxReceiptDelayHours < 0 || in.MaxReceiptDelayHours > 24*30 {
		return refuse(RefusedInvalid, strconv.Itoa(in.MaxReceiptDelayHours),
			"%d hours is not a sensible limit between collection and receipt", in.MaxReceiptDelayHours)
	}
	r.Lab = in
	return nil
}

// PutTubeType adds or replaces a tube type. Tubes already registered keep the
// route they were registered with, so changing a route here changes what
// happens next and never what already happened.
func (r *Register) PutTubeType(in TubeType) error {
	in = in.Normalise()
	if err := in.Validate(); err != nil {
		return err
	}
	for i := range r.TubeTypes {
		if r.TubeTypes[i].Code == in.Code {
			r.TubeTypes[i] = in
			return nil
		}
	}
	r.TubeTypes = append(r.TubeTypes, in)
	SortTubeTypes(r.TubeTypes)
	return nil
}

// RemoveTubeType takes a tube type off the list for future registrations.
func (r *Register) RemoveTubeType(code string) error {
	code = strings.ToLower(strings.TrimSpace(code))
	if len(r.TubeTypes) <= 1 {
		return refuse(RefusedInvalid, code, "this is the only tube type left; the laboratory needs at least one")
	}
	for i, t := range r.TubeTypes {
		if t.Code == code {
			r.TubeTypes = append(r.TubeTypes[:i:i], r.TubeTypes[i+1:]...)
			return nil
		}
	}
	return refuse(RefusedInvalid, code, "%q is not a tube type on the list", code)
}
