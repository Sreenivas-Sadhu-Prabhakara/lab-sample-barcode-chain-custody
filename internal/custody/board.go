package custody

import (
	"sort"
	"time"
)

// The board is the worklist: every tube, where it has got to, and what is in
// the way. Like everything else here it is derived, never stored.

// A BoardRow is one tube on the worklist.
type BoardRow struct {
	Tube     Tube      `json:"tube"`
	Patient  string    `json:"patient"`
	Describe string    `json:"describe"`
	State    TubeState `json:"state"`
	// Status is one of rejected, attention, waiting, complete. attention
	// means the tube has been refused at least once and is not finished —
	// somebody tried to do something with it and could not, which is the row
	// a supervisor wants at the top.
	Status string `json:"status"`
	// WaitingHours is how long since the last thing that happened to it, so a
	// tube sitting on a bench since yesterday is visible as one.
	WaitingHours float64 `json:"waitingHours"`
	// Linked is false when the tube's patient record cannot be found. Such a
	// row is shown, loudly, rather than hidden.
	Linked bool `json:"linked"`
}

// Counts summarise the board.
type Counts struct {
	Tubes     int `json:"tubes"`
	Waiting   int `json:"waiting"`
	Attention int `json:"attention"`
	Complete  int `json:"complete"`
	Rejected  int `json:"rejected"`
	Unlinked  int `json:"unlinked"`
	Refusals  int `json:"refusals"`
}

// Board builds the worklist as of a moment, worst first: broken linkage,
// then rejected, then tubes that have been refused, then tubes waiting, then
// finished ones; within each, the one nothing has happened to for longest
// comes first.
func (r *Register) Board(asOf time.Time) []BoardRow {
	rows := make([]BoardRow, 0, len(r.Tubes))
	for _, tube := range r.Tubes {
		state := r.StateOf(tube)
		row := BoardRow{Tube: tube, State: state}
		if patient, err := r.PatientOf(tube); err == nil {
			row.Linked = true
			row.Patient = patient.Name
			row.Describe = patient.Describe()
		} else {
			row.Describe = "patient record missing — do not report anything from this tube"
		}
		since := tube.RegisteredAt
		if !state.LastAt.IsZero() {
			since = state.LastAt
		}
		if hours := asOf.Sub(since).Hours(); hours > 0 {
			row.WaitingHours = hours
		}
		switch {
		case !row.Linked:
			row.Status = "unlinked"
		case state.Rejected:
			row.Status = "rejected"
		case state.Complete:
			row.Status = "complete"
		case state.Refusals > 0:
			row.Status = "attention"
		default:
			row.Status = "waiting"
		}
		rows = append(rows, row)
	}

	rank := map[string]int{"unlinked": 0, "rejected": 1, "attention": 2, "waiting": 3, "complete": 4}
	sort.SliceStable(rows, func(i, j int) bool {
		if rank[rows[i].Status] != rank[rows[j].Status] {
			return rank[rows[i].Status] < rank[rows[j].Status]
		}
		if rows[i].WaitingHours != rows[j].WaitingHours {
			return rows[i].WaitingHours > rows[j].WaitingHours
		}
		return rows[i].Tube.Accession < rows[j].Tube.Accession
	})
	return rows
}

// Summarise counts a board.
func Summarise(rows []BoardRow) Counts {
	out := Counts{Tubes: len(rows)}
	for _, row := range rows {
		out.Refusals += row.State.Refusals
		switch row.Status {
		case "unlinked":
			out.Unlinked++
		case "rejected":
			out.Rejected++
		case "attention":
			out.Attention++
		case "waiting":
			out.Waiting++
		case "complete":
			out.Complete++
		}
	}
	return out
}
