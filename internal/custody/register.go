package custody

import (
	"fmt"
	"strings"
	"time"
)

// A Lab is the settings a laboratory sets once.
type Lab struct {
	// Name goes on the printed labels.
	Name string `json:"name"`
	// Prefix is the laboratory's own code, the first part of every accession
	// number it issues.
	Prefix string `json:"prefix"`
	// RequireOperator makes a scan name who did it. On by default: a custody
	// log that does not say who handled the sample answers half the question.
	RequireOperator bool `json:"requireOperator"`
	// MaxReceiptDelayHours flags a sample that reached the laboratory more
	// than this long after it was collected. **Check current rules.** There
	// is no single number: the limit depends on the analyte, the tube and the
	// transport, and your own laboratory's documented criteria are the only
	// ones that apply to you. Nought means not set, and the tool says nothing
	// about delay.
	MaxReceiptDelayHours int `json:"maxReceiptDelayHours"`
}

// DefaultLab is the starting settings. The prefix is deliberately a visible
// placeholder rather than something that looks like a real laboratory's code.
func DefaultLab() Lab {
	return Lab{Name: "", Prefix: "LAB", RequireOperator: true, MaxReceiptDelayHours: 0}
}

// A Patient is the person the sample came from.
//
// There is no edit and no delete. If a name was typed wrongly, the tubes
// already labelled under it are rejected and the sample is recollected, which
// is what a laboratory has to do anyway — you cannot peel a label off a tube
// and have the custody trail still mean anything. A tool that let you retype
// the name would turn the record into a story.
type Patient struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Sex          string    `json:"sex,omitempty"`
	AgeYears     int       `json:"ageYears,omitempty"`
	Phone        string    `json:"phone,omitempty"`
	Referrer     string    `json:"referrer,omitempty"`
	Note         string    `json:"note,omitempty"`
	RegisteredAt time.Time `json:"registeredAt"`
	RegisteredBy string    `json:"registeredBy,omitempty"`
}

// Describe is the one line a technician reads off the screen with the tube in
// their hand, to confirm by eye that it is the right person before the sample
// goes on. Name alone is not enough: two Sunil Kumars in one morning is not a
// rare event.
func (p Patient) Describe() string {
	parts := []string{p.Name}
	if p.AgeYears > 0 {
		parts = append(parts, fmt.Sprintf("%d yr", p.AgeYears))
	}
	if p.Sex != "" {
		parts = append(parts, p.Sex)
	}
	parts = append(parts, p.ID)
	return strings.Join(parts, " · ")
}

// A Tube is one labelled container, and the link between it and a patient.
//
// Route, TubeLabel and Cap are copied onto the tube when it is registered,
// never read from the tube-type list afterwards. Editing a tube type must not
// rewrite the route a sample already travelled, which is exactly what reading
// the live list at replay time would do.
type Tube struct {
	Accession    string    `json:"accession"`
	PatientID    string    `json:"patientId"`
	TubeType     string    `json:"tubeType"`
	TubeLabel    string    `json:"tubeLabel"`
	Cap          string    `json:"cap,omitempty"`
	Route        []Station `json:"route"`
	Tests        []string  `json:"tests"`
	CollectedAt  time.Time `json:"collectedAt"`
	CollectedBy  string    `json:"collectedBy,omitempty"`
	RegisteredAt time.Time `json:"registeredAt"`
}

// A Register is everything the tool holds: the settings, the people, the
// tubes and the custody log.
type Register struct {
	Lab           Lab            `json:"lab"`
	Patients      []Patient      `json:"patients"`
	Tubes         []Tube         `json:"tubes"`
	TubeTypes     []TubeType     `json:"tubeTypes"`
	RejectReasons []RejectReason `json:"rejectReasons"`
	Log           Log            `json:"log"`
}

// New starts an empty register with the default tube types and rejection
// reasons.
func New() *Register {
	return &Register{
		Lab:           DefaultLab(),
		Patients:      []Patient{},
		Tubes:         []Tube{},
		TubeTypes:     DefaultTubeTypes(),
		RejectReasons: DefaultRejectReasons(),
		Log:           Log{Events: []ScanEvent{}},
	}
}

// Normalise tidies a register loaded from the data file so the rest of the
// package can assume slices are not nil and codes are lowercase.
func (r *Register) Normalise() {
	r.Lab.Name = strings.TrimSpace(r.Lab.Name)
	r.Lab.Prefix = strings.ToUpper(strings.TrimSpace(r.Lab.Prefix))
	if r.Lab.Prefix == "" {
		r.Lab.Prefix = DefaultLab().Prefix
	}
	if r.Lab.MaxReceiptDelayHours < 0 {
		r.Lab.MaxReceiptDelayHours = 0
	}
	if r.Patients == nil {
		r.Patients = []Patient{}
	}
	if r.Tubes == nil {
		r.Tubes = []Tube{}
	}
	if len(r.TubeTypes) == 0 {
		r.TubeTypes = DefaultTubeTypes()
	}
	for i := range r.TubeTypes {
		r.TubeTypes[i] = r.TubeTypes[i].Normalise()
	}
	if len(r.RejectReasons) == 0 {
		r.RejectReasons = DefaultRejectReasons()
	}
	if r.Log.Events == nil {
		r.Log.Events = []ScanEvent{}
	}
	for i := range r.Tubes {
		if r.Tubes[i].Route == nil {
			r.Tubes[i].Route = []Station{}
		}
		if r.Tubes[i].Tests == nil {
			r.Tubes[i].Tests = []string{}
		}
	}
}

// Verify checks the whole register, not only the hash chain: that the log is
// intact, that no two tubes carry the same accession number, that every
// accession number still checks out, and that every tube's patient is still
// there.
//
// It runs when the data file is loaded. A register that fails it is reported
// rather than used, because a tool whose linkage is broken must not be the
// thing that tells you whose blood is in the tube.
func (r *Register) Verify() error {
	if err := r.Log.Verify(); err != nil {
		return err
	}
	seen := make(map[string]bool, len(r.Tubes))
	patients := make(map[string]bool, len(r.Patients))
	for _, p := range r.Patients {
		if p.ID == "" {
			return fmt.Errorf("a patient record has no identifier")
		}
		if patients[p.ID] {
			return fmt.Errorf("two patient records share the identifier %s", p.ID)
		}
		patients[p.ID] = true
	}
	for _, t := range r.Tubes {
		if _, err := ParseAccession(t.Accession); err != nil {
			return fmt.Errorf("the tube filed as %q does not carry a valid accession number: %w", t.Accession, err)
		}
		if seen[t.Accession] {
			return fmt.Errorf("two tubes are filed under accession number %s", t.Accession)
		}
		seen[t.Accession] = true
		if !patients[t.PatientID] {
			return fmt.Errorf("tube %s is linked to patient %q, who is not on the register", t.Accession, t.PatientID)
		}
		if len(t.Route) == 0 {
			return fmt.Errorf("tube %s has no route", t.Accession)
		}
	}
	for _, e := range r.Log.Events {
		if e.Accession != "" && !seen[e.Accession] {
			return fmt.Errorf("the custody log holds a scan of %s at entry %d, but no such tube is registered", e.Accession, e.Seq)
		}
	}
	return nil
}

// TubeTypeByCode finds a tube type, and refuses rather than inventing one.
func (r *Register) TubeTypeByCode(code string) (TubeType, error) {
	code = strings.ToLower(strings.TrimSpace(code))
	for _, t := range r.TubeTypes {
		if t.Code == code {
			return t, nil
		}
	}
	codes := make([]string, 0, len(r.TubeTypes))
	for _, t := range r.TubeTypes {
		codes = append(codes, t.Code)
	}
	return TubeType{}, refuse(RefusedInvalid, code, "%q is not a tube type this laboratory has set up; the types are %s",
		code, strings.Join(codes, ", "))
}

// FindPatient finds a patient by identifier.
func (r *Register) FindPatient(id string) (Patient, bool) {
	for _, p := range r.Patients {
		if p.ID == id {
			return p, true
		}
	}
	return Patient{}, false
}

// FindTube finds a tube by its canonical accession number.
func (r *Register) FindTube(accession string) (Tube, bool) {
	for _, t := range r.Tubes {
		if t.Accession == accession {
			return t, true
		}
	}
	return Tube{}, false
}

// NextSerial is the next free serial for a two-digit year: one past the
// highest already issued. Nothing is ever deleted, so this cannot collide.
func (r *Register) NextSerial(year int) int {
	highest := 0
	for _, t := range r.Tubes {
		acc, err := ParseAccession(t.Accession)
		if err != nil || acc.Year != year || acc.Prefix != r.Lab.Prefix {
			continue
		}
		if acc.Serial > highest {
			highest = acc.Serial
		}
	}
	return highest + 1
}

// Lookup resolves a scanned string to exactly one tube, or refuses and says
// why.
//
// This is the function the whole tool is built around. There are four ways it
// can fail and all four are loud: the string is not an accession number, its
// check character does not agree with its body, it is a perfectly good
// accession number for a tube nobody registered, or — which must never happen
// — more than one tube answers to it. It never returns the nearest match, and
// it never returns no tube and no error.
func (r *Register) Lookup(scanned string) (Tube, error) {
	acc, err := ParseAccession(scanned)
	if err != nil {
		return Tube{}, err
	}
	matches := make([]Tube, 0, 1)
	for _, t := range r.Tubes {
		if t.Accession == acc.Text {
			matches = append(matches, t)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return Tube{}, refuse(RefusedUnknownTube, acc.Text,
			"%s checks out as an accession number but no tube with it is registered here. Either the label came from another laboratory, or the registration was never saved — do not guess which patient it belongs to",
			acc.Text)
	default:
		return Tube{}, refuse(RefusedAmbiguous, acc.Text,
			"%d tubes are registered under %s. The tool will not choose between them; take the data file to whoever maintains it before any of these samples is reported",
			len(matches), acc.Text)
	}
}

// PatientOf is the patient a tube belongs to, refusing if the link is broken.
// A tube whose patient record is missing is the exact case this tool exists to
// refuse, so it refuses it rather than returning an empty patient.
func (r *Register) PatientOf(tube Tube) (Patient, error) {
	patient, ok := r.FindPatient(tube.PatientID)
	if !ok {
		return Patient{}, refuse(RefusedAmbiguous, tube.Accession,
			"tube %s is linked to patient record %q, which is not on this register. Nothing from this tube can be reported until that is resolved",
			tube.Accession, tube.PatientID)
	}
	return patient, nil
}

// StateOf replays one tube from the log.
func (r *Register) StateOf(tube Tube) TubeState {
	return Replay(tube.Accession, tube.Route, r.Log.For(tube.Accession))
}

// An Identification is the answer to "whose tube is this?": the tube, the
// person, and where it has got to. It is only ever built when all three are
// certain.
type Identification struct {
	Tube     Tube      `json:"tube"`
	Patient  Patient   `json:"patient"`
	Describe string    `json:"describe"`
	State    TubeState `json:"state"`
	// Expect is whether a scan at the station asked about would be accepted,
	// so the screen can say so before anybody presses anything.
	Expect        Station  `json:"expect,omitempty"`
	WouldAccept   bool     `json:"wouldAccept"`
	WouldRefuseBy *Refusal `json:"wouldRefuseBy,omitempty"`
}

// Identify resolves a scanned string all the way to a named person, or
// refuses. station may be empty, in which case no acceptance is predicted.
func (r *Register) Identify(scanned string, station Station) (Identification, error) {
	tube, err := r.Lookup(scanned)
	if err != nil {
		return Identification{}, err
	}
	patient, err := r.PatientOf(tube)
	if err != nil {
		return Identification{}, err
	}
	state := r.StateOf(tube)
	out := Identification{Tube: tube, Patient: patient, Describe: patient.Describe(), State: state}
	if station != "" {
		out.Expect = station
		if err := EvaluateScan(state, station); err != nil {
			ref, _ := AsRefusal(err)
			out.WouldRefuseBy = ref
		} else {
			out.WouldAccept = true
		}
	}
	return out, nil
}
