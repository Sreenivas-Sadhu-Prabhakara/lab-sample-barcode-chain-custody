package custody

import (
	"sort"
	"strings"
)

// A Station is a place in the laboratory where a tube is scanned.
//
// Four of them are route stations: a tube passes through them in order and
// each scan is the evidence that it did. The fifth, reject, is not a place on
// the route — it is the end of the road, scanned when the sample cannot be
// used, and a tube that has been rejected is never accepted anywhere again.
type Station string

const (
	// StationReceipt is the sample arriving at the laboratory and being
	// matched to its registration. Every route starts here.
	StationReceipt Station = "receipt"
	// StationCentrifuge is the sample being spun. Whole-blood tubes skip it.
	StationCentrifuge Station = "centrifuge"
	// StationAnalyser is the sample being loaded on the analyser.
	StationAnalyser Station = "analyser"
	// StationReport is custody passing to whoever issues the report. This
	// tool stops here: it does not generate reports.
	StationReport Station = "report"
	// StationReject takes the sample out of play, with a reason.
	StationReject Station = "reject"
)

// RouteStations are the stations a route may be built from, in their
// conventional order.
func RouteStations() []Station {
	return []Station{StationReceipt, StationCentrifuge, StationAnalyser, StationReport}
}

// AllStations are every station a scan may name.
func AllStations() []Station {
	return append(RouteStations(), StationReject)
}

// Label is how a station is written on screen and in an exported log.
func (s Station) Label() string {
	switch s {
	case StationReceipt:
		return "Receipt"
	case StationCentrifuge:
		return "Centrifuge"
	case StationAnalyser:
		return "Analyser"
	case StationReport:
		return "Handed to reporting"
	case StationReject:
		return "Rejected"
	}
	return string(s)
}

// ParseStation reads a station name, and refuses anything else rather than
// quietly logging a scan at a station that does not exist.
func ParseStation(raw string) (Station, error) {
	cleaned := Station(strings.ToLower(strings.TrimSpace(raw)))
	for _, s := range AllStations() {
		if s == cleaned {
			return s, nil
		}
	}
	names := make([]string, 0, len(AllStations()))
	for _, s := range AllStations() {
		names = append(names, string(s))
	}
	return "", refuse(RefusedInvalid, raw, "%q is not a station in this laboratory; the stations are %s",
		raw, strings.Join(names, ", "))
}

// A TubeType is a kind of tube with the route its samples take.
//
// The route is per tube type because it really is: a lavender-top EDTA tube
// for a full blood count is never spun, and sending it to the centrifuge
// station would be an error the tool should catch, not a step it should
// expect. A gold-top serum tube is spun before anything can be measured on it.
//
// Cap colours are a convention. ISO 6710 covers single-use containers for
// venous blood specimen collection, but the colour on the cap in front of you
// is the manufacturer's, and it varies — so the colour here is a note to help
// a technician recognise the tube, never something the tool reasons from.
type TubeType struct {
	Code  string    `json:"code"`
	Label string    `json:"label"`
	Cap   string    `json:"cap"`
	Route []Station `json:"route"`
	Note  string    `json:"note"`
}

// DefaultTubeTypes is a starting list, not a standard. Every field is editable
// and the routes are what the laboratory says they are.
func DefaultTubeTypes() []TubeType {
	spun := []Station{StationReceipt, StationCentrifuge, StationAnalyser, StationReport}
	whole := []Station{StationReceipt, StationAnalyser, StationReport}
	return []TubeType{
		{Code: "edta", Label: "EDTA whole blood", Cap: "lavender or purple (varies by maker)", Route: whole,
			Note: "Haematology — full blood count, ESR, HbA1c. Not spun, so the centrifuge is not on its route."},
		{Code: "serum", Label: "Serum, clot activator with gel", Cap: "gold or red (varies by maker)", Route: spun,
			Note: "Most biochemistry and serology. Must clot, then be spun, before anything is measured."},
		{Code: "citrate", Label: "Sodium citrate", Cap: "light blue (varies by maker)", Route: spun,
			Note: "Coagulation — PT/INR, APTT. Fill volume matters; an underfilled citrate tube is a reject."},
		{Code: "fluoride", Label: "Fluoride oxalate", Cap: "grey (varies by maker)", Route: spun,
			Note: "Glucose and lactate, where the fluoride stops glycolysis in the tube."},
		{Code: "heparin", Label: "Lithium heparin", Cap: "green (varies by maker)", Route: spun,
			Note: "Plasma chemistry where serum will not do."},
		{Code: "urine", Label: "Urine container", Cap: "yellow or plain (varies by maker)", Route: whole,
			Note: "Routine urine examination and culture. Not a tube, but it carries a label and a custody trail like one."},
	}
}

// Normalise tidies a tube type as it comes off the wire or out of the file.
func (t TubeType) Normalise() TubeType {
	t.Code = strings.ToLower(strings.TrimSpace(t.Code))
	t.Label = strings.TrimSpace(t.Label)
	t.Cap = strings.TrimSpace(t.Cap)
	t.Note = strings.TrimSpace(t.Note)
	if t.Route == nil {
		t.Route = []Station{}
	}
	return t
}

// Validate refuses a tube type that would make the state machine meaningless:
// no code, no route, a station that does not exist, a station twice, or a
// route that does not begin at receipt.
func (t TubeType) Validate() error {
	if t.Code == "" {
		return refuse(RefusedInvalid, "", "a tube type needs a short code")
	}
	for i := 0; i < len(t.Code); i++ {
		c := t.Code[i]
		if !(c >= 'a' && c <= 'z') && !(c >= '0' && c <= '9') && c != '-' {
			return refuse(RefusedInvalid, t.Code, "the tube type code %q must be lowercase letters, digits and dashes", t.Code)
		}
	}
	if t.Label == "" {
		return refuse(RefusedInvalid, t.Code, "the tube type %q needs a name a technician will recognise", t.Code)
	}
	if len(t.Route) == 0 {
		return refuse(RefusedInvalid, t.Code, "the tube type %q has no route, so no scan could ever be in order", t.Code)
	}
	seen := map[Station]bool{}
	for _, station := range t.Route {
		if station == StationReject {
			return refuse(RefusedInvalid, t.Code, "reject is not a step on a route; it is how a sample leaves one")
		}
		known := false
		for _, s := range RouteStations() {
			if s == station {
				known = true
			}
		}
		if !known {
			return refuse(RefusedInvalid, t.Code, "%q is not a station a route can contain", string(station))
		}
		if seen[station] {
			return refuse(RefusedInvalid, t.Code, "the route for %q passes %s twice; a station is scanned once", t.Code, station.Label())
		}
		seen[station] = true
	}
	if t.Route[0] != StationReceipt {
		return refuse(RefusedInvalid, t.Code, "the route for %q starts at %s; every route starts at receipt, because a sample cannot be anywhere before it has arrived",
			t.Code, t.Route[0].Label())
	}
	return nil
}

// Position is where a station sits on this route, and whether it is on it at
// all.
func (t TubeType) Position(station Station) (int, bool) {
	for i, s := range t.Route {
		if s == station {
			return i, true
		}
	}
	return 0, false
}

// RejectReason is one line of the laboratory's own rejection list.
type RejectReason struct {
	Code  string `json:"code"`
	Label string `json:"label"`
}

// DefaultRejectReasons is the laboratory's own list, shipped with the reasons
// small laboratories write on their rejection registers. It is not taken from
// any standard and no standard is claimed for it: edit it to match the
// criteria your own laboratory has documented.
func DefaultRejectReasons() []RejectReason {
	return []RejectReason{
		{Code: "haemolysed", Label: "Haemolysed"},
		{Code: "clotted", Label: "Clotted"},
		{Code: "insufficient", Label: "Insufficient volume for the tests requested"},
		{Code: "wrong-tube", Label: "Collected in the wrong tube for the test"},
		{Code: "unlabelled", Label: "Unlabelled or label unreadable"},
		{Code: "mislabelled", Label: "Label does not match the request"},
		{Code: "leaked", Label: "Leaked or broken in transit"},
		{Code: "delayed", Label: "Too long between collection and receipt"},
		{Code: "expired-tube", Label: "Collection tube past its expiry"},
		{Code: "other", Label: "Other — write it in the note"},
	}
}

// SortTubeTypes keeps the list in a stable order for the interface.
func SortTubeTypes(types []TubeType) {
	sort.SliceStable(types, func(i, j int) bool { return types[i].Code < types[j].Code })
}

// RouteText writes a route as it reads on screen: receipt → analyser →
// reporting.
func RouteText(route []Station) string {
	parts := make([]string, 0, len(route))
	for _, s := range route {
		parts = append(parts, s.Label())
	}
	if len(parts) == 0 {
		return "no route"
	}
	return strings.Join(parts, " → ")
}
