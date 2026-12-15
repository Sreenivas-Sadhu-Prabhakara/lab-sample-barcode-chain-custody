package main

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/lab-sample-barcode-chain-custody/internal/custody"
)

// maxBodyBytes caps every request body. Nothing the interface sends is large.
const maxBodyBytes = 1 << 20 // 1 MiB

// Server wires the local web interface and the JSON API over one Store.
//
// Everything is same-origin: the interface is served from the binary and talks
// to /api on the same loopback address. There is no other origin involved and
// no outbound request of any kind.
//
// One rule runs through every handler: a refusal is never a 200. If the tool
// could not say which patient a tube belongs to, the response carries a status
// that says so, a code the interface can branch on, and a sentence a
// technician can read. There is no handler that answers an unanswerable
// question with an empty body and a success.
type Server struct {
	store *Store
	ui    fs.FS
	mux   *http.ServeMux
	now   func() time.Time
}

// NewServer builds the router.
func NewServer(store *Store, ui fs.FS) *Server {
	s := &Server{store: store, ui: ui, mux: http.NewServeMux(), now: func() time.Time { return time.Now().UTC() }}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.Handle("GET /", http.FileServerFS(s.ui))

	s.mux.HandleFunc("GET /api/state", s.handleState)
	s.mux.HandleFunc("GET /api/board", s.handleBoard)
	s.mux.HandleFunc("GET /api/identify", s.handleIdentify)
	s.mux.HandleFunc("GET /api/label.svg", s.handleLabel)
	s.mux.HandleFunc("GET /api/log", s.handleLog)
	s.mux.HandleFunc("GET /api/log.csv", s.handleLogCSV)
	s.mux.HandleFunc("GET /api/tubes.csv", s.handleTubesCSV)

	s.mux.HandleFunc("POST /api/intake", s.handleIntake)
	s.mux.HandleFunc("POST /api/scan", s.handleScan)
	s.mux.HandleFunc("PUT /api/settings", s.handleSettings)
	s.mux.HandleFunc("PUT /api/tube-type", s.handlePutTubeType)
	s.mux.HandleFunc("DELETE /api/tube-type", s.handleDeleteTubeType)
}

// ---------- reads ----------

type stationInfo struct {
	Code  custody.Station `json:"code"`
	Label string          `json:"label"`
}

type stateResponse struct {
	Now           time.Time                  `json:"now"`
	DataFile      string                     `json:"dataFile"`
	Lab           custody.Lab                `json:"lab"`
	TubeTypes     []custody.TubeType         `json:"tubeTypes"`
	RejectReasons []custody.RejectReason     `json:"rejectReasons"`
	Stations      []stationInfo              `json:"stations"`
	RouteStations []stationInfo              `json:"routeStations"`
	Chain         custody.ChainStatus        `json:"chain"`
	Counts        custody.Counts             `json:"counts"`
	Rejections    []custody.RejectionSummary `json:"rejections"`
	Unresolved    []custody.ScanEvent        `json:"unresolved"`
	NextSerial    int                        `json:"nextSerial"`
	Year          int                        `json:"year"`
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	now := s.now()
	out := stateResponse{
		Now:        now,
		DataFile:   s.store.Path(),
		Year:       now.Year() % 100,
		Unresolved: []custody.ScanEvent{},
	}
	for _, station := range custody.AllStations() {
		out.Stations = append(out.Stations, stationInfo{Code: station, Label: station.Label()})
	}
	for _, station := range custody.RouteStations() {
		out.RouteStations = append(out.RouteStations, stationInfo{Code: station, Label: station.Label()})
	}
	s.store.Read(func(reg *custody.Register) {
		out.Lab = reg.Lab
		out.TubeTypes = append([]custody.TubeType{}, reg.TubeTypes...)
		out.RejectReasons = append([]custody.RejectReason{}, reg.RejectReasons...)
		out.Chain = reg.Chain()
		out.Counts = custody.Summarise(reg.Board(now))
		out.Rejections = reg.Rejections()
		out.Unresolved = append(out.Unresolved, reg.Log.Unresolved()...)
		out.NextSerial = reg.NextSerial(out.Year)
	})
	writeJSON(w, http.StatusOK, out)
}

type boardResponse struct {
	AsOf   time.Time           `json:"asOf"`
	Rows   []custody.BoardRow  `json:"rows"`
	Counts custody.Counts      `json:"counts"`
	Chain  custody.ChainStatus `json:"chain"`
}

func (s *Server) handleBoard(w http.ResponseWriter, r *http.Request) {
	now := s.now()
	out := boardResponse{AsOf: now, Rows: []custody.BoardRow{}}
	s.store.Read(func(reg *custody.Register) {
		out.Rows = append(out.Rows, reg.Board(now)...)
		out.Chain = reg.Chain()
	})
	out.Counts = custody.Summarise(out.Rows)
	writeJSON(w, http.StatusOK, out)
}

// handleIdentify answers "whose tube is this, and would a scan here be
// accepted?" without recording anything. It is what the interface calls as a
// barcode is scanned, so the operator sees the name before they commit.
func (s *Server) handleIdentify(w http.ResponseWriter, r *http.Request) {
	scanned := r.URL.Query().Get("scanned")
	var station custody.Station
	if raw := strings.TrimSpace(r.URL.Query().Get("station")); raw != "" {
		parsed, err := custody.ParseStation(raw)
		if err != nil {
			writeRefusal(w, err)
			return
		}
		station = parsed
	}
	var out custody.Identification
	var err error
	s.store.Read(func(reg *custody.Register) { out, err = reg.Identify(scanned, station) })
	if err != nil {
		writeRefusal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleLabel(w http.ResponseWriter, r *http.Request) {
	accession := r.URL.Query().Get("accession")
	var svg string
	var err error
	s.store.Read(func(reg *custody.Register) {
		var tube custody.Tube
		tube, err = reg.Lookup(accession)
		if err != nil {
			return
		}
		var in custody.LabelInput
		in, err = reg.LabelFor(tube)
		if err != nil {
			return
		}
		svg, err = custody.LabelSVG(in)
	})
	if err != nil {
		writeRefusal(w, err)
		return
	}
	w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	_, _ = io.WriteString(w, svg)
}

type logResponse struct {
	Accession string              `json:"accession,omitempty"`
	Events    []custody.ScanEvent `json:"events"`
	Chain     custody.ChainStatus `json:"chain"`
}

func (s *Server) handleLog(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	out := logResponse{Events: []custody.ScanEvent{}}
	limit := 100
	if raw := strings.TrimSpace(query.Get("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 5000 {
			writeError(w, http.StatusBadRequest, fmt.Errorf("%q is not a number of entries to show", raw))
			return
		}
		limit = parsed
	}

	if raw := strings.TrimSpace(query.Get("accession")); raw != "" {
		acc, err := custody.ParseAccession(raw)
		if err != nil {
			writeRefusal(w, err)
			return
		}
		out.Accession = acc.Text
		s.store.Read(func(reg *custody.Register) {
			out.Events = append(out.Events, reg.Log.For(acc.Text)...)
			out.Chain = reg.Chain()
		})
		writeJSON(w, http.StatusOK, out)
		return
	}

	s.store.Read(func(reg *custody.Register) {
		out.Events = append(out.Events, reg.Log.Recent(limit)...)
		out.Chain = reg.Chain()
	})
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleLogCSV(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="custody-log.csv"`)
	s.store.Read(func(reg *custody.Register) {
		_ = custody.WriteLogCSV(w, &reg.Log)
	})
}

func (s *Server) handleTubesCSV(w http.ResponseWriter, r *http.Request) {
	now := s.now()
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="tube-register.csv"`)
	s.store.Read(func(reg *custody.Register) {
		_ = custody.WriteTubeCSV(w, reg, now)
	})
}

// ---------- writes ----------

type intakeResponse struct {
	custody.IntakeResult
	Labels []labelRef `json:"labels"`
}

type labelRef struct {
	Accession string `json:"accession"`
	URL       string `json:"url"`
}

func (s *Server) handleIntake(w http.ResponseWriter, r *http.Request) {
	var in custody.IntakeRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	now := s.now()
	var result custody.IntakeResult
	err := s.store.Write(func(reg *custody.Register) (bool, error) {
		var err error
		result, err = reg.Intake(in, now)
		return err == nil, err
	})
	if err != nil {
		writeRefusal(w, err)
		return
	}
	out := intakeResponse{IntakeResult: result, Labels: []labelRef{}}
	for _, tube := range result.Tubes {
		out.Labels = append(out.Labels, labelRef{
			Accession: tube.Accession,
			URL:       "/api/label.svg?accession=" + urlQueryEscape(tube.Accession),
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// handleScan records a scan. A refused scan is still written to the custody
// log — that is the point of the log — and the response carries both the entry
// that was written and the refusal, with a status that is not 2xx.
func (s *Server) handleScan(w http.ResponseWriter, r *http.Request) {
	var in custody.ScanRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	now := s.now()
	var result custody.ScanResult
	err := s.store.Write(func(reg *custody.Register) (bool, error) {
		var err error
		result, err = reg.Record(in, now)
		// A refusal that reached the log still has to be saved; Record
		// returns the written entry alongside the error, and Event.Seq is
		// nought only when nothing was written at all.
		return result.Event.Seq > 0, err
	})
	if err != nil {
		writeScanRefusal(w, result, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	var in custody.Lab
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	err := s.store.Write(func(reg *custody.Register) (bool, error) {
		if err := reg.SetLab(in); err != nil {
			return false, err
		}
		return true, nil
	})
	if err != nil {
		writeRefusal(w, err)
		return
	}
	s.handleState(w, r)
}

func (s *Server) handlePutTubeType(w http.ResponseWriter, r *http.Request) {
	var in custody.TubeType
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	err := s.store.Write(func(reg *custody.Register) (bool, error) {
		if err := reg.PutTubeType(in); err != nil {
			return false, err
		}
		return true, nil
	})
	if err != nil {
		writeRefusal(w, err)
		return
	}
	s.handleState(w, r)
}

func (s *Server) handleDeleteTubeType(w http.ResponseWriter, r *http.Request) {
	code := r.URL.Query().Get("code")
	err := s.store.Write(func(reg *custody.Register) (bool, error) {
		if err := reg.RemoveTubeType(code); err != nil {
			return false, err
		}
		return true, nil
	})
	if err != nil {
		writeRefusal(w, err)
		return
	}
	s.handleState(w, r)
}

// ---------- plumbing ----------

// statusForRefusal maps a refusal to the status code that says the same thing
// in HTTP terms. Nothing maps to 200.
func statusForRefusal(code string) int {
	switch code {
	case custody.RefusedUnknownTube:
		return http.StatusNotFound
	case custody.RefusedAmbiguous,
		custody.RefusedDuplicateStation,
		custody.RefusedOutOfOrder,
		custody.RefusedRejectedSample,
		custody.RefusedCompleted,
		custody.RefusedNotOnRoute,
		custody.RefusedBackDated:
		return http.StatusConflict
	default:
		return http.StatusBadRequest
	}
}

type errorResponse struct {
	Error  string `json:"error"`
	Code   string `json:"code"`
	Reason string `json:"reason"`
	Detail string `json:"detail,omitempty"`
}

func writeRefusal(w http.ResponseWriter, err error) {
	if refusal, ok := custody.AsRefusal(err); ok {
		writeJSON(w, statusForRefusal(refusal.Code), errorResponse{
			Error: refusal.Reason, Code: refusal.Code, Reason: refusal.Reason, Detail: refusal.Detail,
		})
		return
	}
	writeError(w, http.StatusBadRequest, err)
}

type scanRefusalResponse struct {
	custody.ScanResult
	Error string `json:"error"`
	Code  string `json:"code"`
}

func writeScanRefusal(w http.ResponseWriter, result custody.ScanResult, err error) {
	refusal, ok := custody.AsRefusal(err)
	if !ok {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, statusForRefusal(refusal.Code), scanRefusalResponse{
		ScanResult: result, Error: refusal.Reason, Code: refusal.Code,
	})
}

func decodeBody(r *http.Request, target any) error {
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("could not read the request: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(true)
	_ = encoder.Encode(payload)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, errorResponse{Error: err.Error(), Code: custody.RefusedInvalid, Reason: err.Error()})
}

// urlQueryEscape escapes a value for a query string. The accession numbers
// this builds URLs for are alphanumeric with dashes and an occasional
// asterisk, and the asterisk is the one that has to be escaped.
func urlQueryEscape(value string) string {
	var b strings.Builder
	for i := 0; i < len(value); i++ {
		c := value[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' {
			b.WriteByte(c)
			continue
		}
		fmt.Fprintf(&b, "%%%02X", c)
	}
	return b.String()
}
