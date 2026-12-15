package custody

import (
	"errors"
	"fmt"
)

// A Refusal is this tool saying no, and saying why.
//
// It is the product. A sample custody tool that guesses which patient a tube
// belongs to is worse than no tool at all, because it launders a guess into a
// record. So every place in this package that cannot be certain returns a
// Refusal with a reason a human can read, and there is no code path anywhere
// that answers a question it could not answer with an empty result and a
// success.
//
// Code is for the interface and the tests; Reason is for the person holding
// the tube. Reason is never empty — NewRefusal will not build one without it,
// and TestEveryRefusalCarriesAReason walks the codes to prove it.
type Refusal struct {
	Code   string `json:"code"`
	Reason string `json:"reason"`
	// Detail names the thing that was refused — the scanned string, the
	// station, the accession number — so the log says what happened and not
	// merely that something did.
	Detail string `json:"detail,omitempty"`
}

// The refusal codes. Each one is a different way a sample can be about to be
// confused with another sample.
const (
	// RefusedUnreadable: the scanned string is not an accession number at all.
	RefusedUnreadable = "unreadable"
	// RefusedCheckCharacter: it has the right shape but the check character
	// does not agree with the body, so a character was misread or mistyped.
	RefusedCheckCharacter = "check-character"
	// RefusedUnknownTube: a well-formed accession number that is not on the
	// register. Scanning a tube nobody registered is how a sample ends up
	// with somebody else's name on it.
	RefusedUnknownTube = "unknown-tube"
	// RefusedAmbiguous: more than one tube answers to it. This must never
	// happen; if it does, the tool stops rather than picking one.
	RefusedAmbiguous = "ambiguous"
	// RefusedDuplicateStation: this tube has already been accepted at this
	// station.
	RefusedDuplicateStation = "duplicate-station"
	// RefusedOutOfOrder: a station earlier in this tube's route has not been
	// done yet.
	RefusedOutOfOrder = "out-of-order"
	// RefusedRejectedSample: the sample was rejected; it goes no further.
	RefusedRejectedSample = "sample-rejected"
	// RefusedCompleted: the route is finished and reporting has it.
	RefusedCompleted = "already-reported"
	// RefusedNotOnRoute: the station is not part of this tube type's route.
	RefusedNotOnRoute = "not-on-route"
	// RefusedBackDated: a scan timestamped before the last one in the log.
	RefusedBackDated = "back-dated"
	// RefusedInvalid: a field the tool cannot use — an empty name, an unknown
	// station, a tube type nobody configured.
	RefusedInvalid = "invalid"
)

// refusalCodes is every code above, for the test that each one can be built
// and carries a reason.
var refusalCodes = []string{
	RefusedUnreadable, RefusedCheckCharacter, RefusedUnknownTube, RefusedAmbiguous,
	RefusedDuplicateStation, RefusedOutOfOrder, RefusedRejectedSample, RefusedCompleted,
	RefusedNotOnRoute, RefusedBackDated, RefusedInvalid,
}

// NewRefusal builds a refusal. A refusal with no reason is a bug, so an empty
// reason becomes a visible one rather than an empty string that would reach
// somebody's screen as a blank error.
func NewRefusal(code, detail, reason string) *Refusal {
	if reason == "" {
		reason = "refused, and the reason was not recorded — this is a bug in the tool, please report it"
	}
	if code == "" {
		code = RefusedInvalid
	}
	return &Refusal{Code: code, Reason: reason, Detail: detail}
}

func (r *Refusal) Error() string { return r.Reason }

// refuse is the short form used inside the package.
func refuse(code, detail, format string, args ...any) *Refusal {
	return NewRefusal(code, detail, fmt.Sprintf(format, args...))
}

// errRefusal is a refusal with no particular code, for malformed input that
// does not need one of its own.
func errRefusal(reason string) *Refusal {
	return NewRefusal(RefusedInvalid, "", reason)
}

// AsRefusal pulls the refusal out of an error, so the HTTP layer can give the
// interface the code as well as the sentence.
func AsRefusal(err error) (*Refusal, bool) {
	var r *Refusal
	if errors.As(err, &r) {
		return r, true
	}
	return nil, false
}
